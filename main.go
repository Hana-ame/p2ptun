package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	hyClient "github.com/apernet/hysteria/core/v2/client"
	"github.com/pion/webrtc/v4"
	quic "github.com/quic-go/quic-go"
)

const (
	version = "0.5.2"

	defaultBroker = "wss://0.peerjs.com,wss://1.peerjs.com"
	defaultKey    = "peerjs"
	defaultSTUN   = "stun:stun.cloudflare.com:3478,stun:stun.l.google.com:19302,stun:stun.miwifi.com:3478,stun:stun.qq.com:3478,stun:stun.chat.bilibili.com:3478"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	applyNetFix() // Termux 无 resolv.conf / CA 路径修复 / 真实 DNS 探测 (netfix.go)

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "expose":
		log.Printf("p2ptun %s starting (active DNS: %s)", version, strings.Join(getActiveDNS(), ", "))
		runExpose(os.Args[2:])
	case "connect":
		log.Printf("p2ptun %s starting (active DNS: %s)", version, strings.Join(getActiveDNS(), ", "))
		runConnect(os.Args[2:])
	case "status":
		runStatusCmd(os.Args[2:])
	case "stop":
		runStopCmd(os.Args[2:])
	case "service":
		runServiceCmd(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println("p2ptun " + version)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `p2ptun %s - P2P tunnel for TCP and IPC endpoints over PeerJS SCTP scheduling + Native UDP (Hysteria 2 / QUIC)

expose   (run where the target service lives, e.g. WSL / Linux server / Windows named pipe):
  p2ptun expose [TUNNEL_NAME] -secret SECRET [-target 127.0.0.1:22] [-proto hy2|quic|classic|dc-quic] [-bandwidth 50] [-daemon]
  (隧道名可直接传参，或通过 -id / -peer / -name 指定，认知负荷为零)

connect  (run on the remote client side, e.g. Termux / laptop):
  p2ptun connect [TUNNEL_NAME] -secret SECRET [-listen 127.0.0.1:2222] [-proto hy2|quic|classic|dc-quic] [-bandwidth 50] [-daemon]
  (目标隧道名可直接传参，或通过 -id / -peer / -name 指定，认知负荷为零)

endpoint addresses (-target / -listen; inferred from the address alone, no prefix):
  host:port    -> TCP, e.g. 127.0.0.1:22
  anything else -> IPC: Unix socket path (/tmp/cua.sock) or Windows named pipe (\\.\pipe\cua-driver)
  -target and -listen are independent: TCP and IPC mix in either direction
  examples:
    p2ptun.exe expose cua -secret s -target \\.\pipe\cua-driver
    p2ptun.exe connect cua -secret s -listen \\.\pipe\cua-driver-tunnel
    p2ptun expose svc -secret s -target /tmp/service.sock

daemon & management commands:
  p2ptun status  [-mode expose|connect] [-status-addr 127.0.0.1:18222]
  p2ptun stop    [-mode expose|connect] [-pidfile PATH]
  p2ptun service [systemd|termux] [expose|connect]

common flags (env fallbacks in parens):
  -id, -peer, -name ID  隧道标识/名称 (expose 与 connect 完全通用) (P2PTUN_ID / P2PTUN_PEER / P2PTUN_NAME)
  -secret S         pairing secret, must match both sides  (P2PTUN_SECRET)
  -target ADDR      exposed endpoint (expose): host:port=TCP, else IPC (unix socket path / \\.\pipe\<name>)  (P2PTUN_TARGET=127.0.0.1:22)
  -listen ADDR      local listen endpoint (connect): host:port=TCP, else IPC (unix socket path / \\.\pipe\<name>)  (P2PTUN_LISTEN=127.0.0.1:2222)
  -proto P          transport: hy2, quic, classic, dc-quic  (P2PTUN_PROTO=hy2)
  -bandwidth MB     Brutal CC target bandwidth in Mbps     (P2PTUN_BANDWIDTH=50)
  -broker CSV       signaling brokers, comma-separated     (P2PTUN_BROKER=%s)
  -key K            PeerJS api key                         (P2PTUN_KEY=peerjs)
  -stun CSV         STUN servers, comma-separated          (P2PTUN_STUN)
  -turn CSV         optional TURN servers (user:pass@url)  (P2PTUN_TURN)
  -force-relay      force TURN relay mode for strict NATs  (P2PTUN_FORCE_RELAY)
  -ice-ports MIN-MAX UDP port range for ICE candidates     (P2PTUN_ICE_PORTS)
  -nat1to1 IP       advertise external 1:1 NAT IP          (P2PTUN_NAT1TO1)
  -proxy URL        HTTP/HTTPS proxy for signaling WS      (P2PTUN_PROXY)
  -keep-proxy       keep system HTTP_PROXY for signaling   (P2PTUN_KEEP_PROXY)
  -keepalive DUR    tunnel ping interval (default 10s)     (P2PTUN_KEEPALIVE)
  -max-peers N      max concurrent peers on expose (16)    (P2PTUN_MAX_PEERS)
  -on-demand        connect only when local connection arrives  (P2PTUN_ON_DEMAND)
  -idle-timeout DUR close idle on-demand tunnel (10m)      (P2PTUN_IDLE_TIMEOUT)
  -daemon, -d       run in background daemon mode          (P2PTUN_DAEMON)
  -pidfile PATH     write process PID to file              (P2PTUN_PIDFILE)
  -logfile PATH     rotating log output path               (P2PTUN_LOGFILE)
  -status-addr H:P  local HTTP status/control panel addr   (P2PTUN_STATUS_ADDR, optional, disabled by default)
  -panel-addr H:P   alias for -status-addr
`, version, defaultBroker)
}

type config struct {
	mode          string
	id            string
	idExplicit    bool
	peer          string
	secret        string
	target        string
	listen        string
	broker        string
	brokers       []string
	key           string
	stun          []string
	turn          []string
	forceRelay    bool
	icePorts      string
	nat1to1       []string
	proxy         string
	keepProxy     bool
	keepalive     time.Duration
	maxPeers      int
	onDemand      bool
	idleTimeout   time.Duration
	daemon        bool
	pidFile       string
	logFile       string
	logMaxMB      int
	statusAddr    string
	proto         string
	bandwidthMbps int
	useQUIC       bool
}

func (c config) effectiveProto() string {
	if c.proto != "" {
		return normalizeProto(c.proto)
	}
	if c.useQUIC {
		return "dc-quic"
	}
	return "classic"
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envBool(key string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func envBoolDefault(key string, def bool) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return def
	}
	return v == "1" || v == "true" || v == "yes" || v == "on"
}

func envInt(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func envDuration(key string, def time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			return d
		}
	}
	return def
}

func extractTunnelPositionalAndFilterArgs(args []string) (string, []string) {
	var filtered []string
	var posName string
	valueFlags := map[string]bool{
		"id": true, "peer": true, "name": true,
		"secret": true, "target": true, "listen": true,
		"broker": true, "key": true, "proto": true,
		"transport": true, "bandwidth": true, "stun": true,
		"turn": true, "nat1to1": true, "ice-ports": true,
		"proxy": true, "keepalive": true, "max-peers": true,
		"idle-timeout": true, "pidfile": true, "logfile": true,
		"log-max-mb": true, "status-addr": true, "panel-addr": true,
		"control-addr": true,
	}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			for j := i + 1; j < len(args); j++ {
				if posName == "" && args[j] != "" {
					posName = args[j]
				}
			}
			break
		}
		if strings.HasPrefix(arg, "-") {
			flagName := strings.TrimLeft(arg, "-")
			if eqIdx := strings.Index(flagName, "="); eqIdx >= 0 {
				filtered = append(filtered, arg)
			} else if valueFlags[flagName] {
				filtered = append(filtered, arg)
				if i+1 < len(args) {
					i++
					filtered = append(filtered, args[i])
				}
			} else {
				filtered = append(filtered, arg)
			}
		} else {
			if posName == "" && arg != "" {
				posName = arg
			}
		}
	}
	return posName, filtered
}

func parseConfig(args []string, mode string) (config, error) {
	posTunnel, filteredArgs := extractTunnelPositionalAndFilterArgs(args)

	fs := flag.NewFlagSet(mode, flag.ContinueOnError)
	defProto := envOr("P2PTUN_PROTO", envOr("P2PTUN_TRANSPORT", "hy2"))

	envID := strings.TrimSpace(os.Getenv("P2PTUN_ID"))
	envPeer := strings.TrimSpace(os.Getenv("P2PTUN_PEER"))
	envName := strings.TrimSpace(os.Getenv("P2PTUN_NAME"))

	cfg := config{
		mode:          mode,
		secret:        envOr("P2PTUN_SECRET", ""),
		target:        envOr("P2PTUN_TARGET", "127.0.0.1:22"),
		listen:        envOr("P2PTUN_LISTEN", "127.0.0.1:2222"),
		broker:        envOr("P2PTUN_BROKER", defaultBroker),
		key:           envOr("P2PTUN_KEY", defaultKey),
		stun:          splitCSV(envOr("P2PTUN_STUN", defaultSTUN)),
		turn:          splitCSV(envOr("P2PTUN_TURN", "")),
		forceRelay:    envBool("P2PTUN_FORCE_RELAY"),
		icePorts:      envOr("P2PTUN_ICE_PORTS", ""),
		nat1to1:       splitCSV(envOr("P2PTUN_NAT1TO1", "")),
		proxy:         envOr("P2PTUN_PROXY", ""),
		keepProxy:     envBool("P2PTUN_KEEP_PROXY"),
		keepalive:     envDuration("P2PTUN_KEEPALIVE", 10*time.Second),
		maxPeers:      envInt("P2PTUN_MAX_PEERS", 16),
		onDemand:      envBool("P2PTUN_ON_DEMAND"),
		idleTimeout:   envDuration("P2PTUN_IDLE_TIMEOUT", 10*time.Minute),
		daemon:        envBool("P2PTUN_DAEMON"),
		pidFile:       envOr("P2PTUN_PIDFILE", ""),
		logFile:       envOr("P2PTUN_LOGFILE", ""),
		logMaxMB:      envInt("P2PTUN_LOG_MAX_MB", 10),
		statusAddr:    envOr("P2PTUN_STATUS_ADDR", envOr("P2PTUN_PANEL_ADDR", envOr("P2PTUN_CONTROL_ADDR", ""))),
		proto:         defProto,
		bandwidthMbps: envInt("P2PTUN_BANDWIDTH", 50),
		useQUIC:       envBoolDefault("P2PTUN_QUIC", true),
	}

	var flagID, flagPeer, flagName string
	fs.StringVar(&flagID, "id", "", "tunnel name or peer id (expose & connect)")
	fs.StringVar(&flagPeer, "peer", "", "tunnel name or peer id (expose & connect)")
	fs.StringVar(&flagName, "name", "", "tunnel name (expose & connect)")
	fs.StringVar(&cfg.secret, "secret", cfg.secret, "pairing secret")
	fs.StringVar(&cfg.target, "target", cfg.target, "target endpoint (expose): host:port (TCP) or IPC (unix socket path / \\\\.\\pipe\\<name>)")
	fs.StringVar(&cfg.listen, "listen", cfg.listen, "local listen endpoint (connect): host:port (TCP) or IPC (unix socket path / \\\\.\\pipe\\<name>)")
	fs.StringVar(&cfg.broker, "broker", cfg.broker, "signaling broker URL(s), comma separated")
	fs.StringVar(&cfg.key, "key", cfg.key, "PeerJS api key")
	fs.StringVar(&cfg.proto, "proto", cfg.proto, "transport protocol: hy2 (default), quic, classic, dc-quic")
	transportAlias := ""
	fs.StringVar(&transportAlias, "transport", "", "alias for -proto (hy2, quic, classic)")
	fs.IntVar(&cfg.bandwidthMbps, "bandwidth", cfg.bandwidthMbps, "target bandwidth in Mbps for Hysteria 2 Brutal CC")
	stun := ""
	fs.StringVar(&stun, "stun", "", "STUN servers, comma separated")
	turn := ""
	fs.StringVar(&turn, "turn", "", "TURN servers, comma separated")
	nat1to1 := ""
	fs.StringVar(&nat1to1, "nat1to1", "", "1:1 NAT external IPs, comma separated")
	fs.BoolVar(&cfg.forceRelay, "force-relay", cfg.forceRelay, "force TURN relay transport")
	fs.StringVar(&cfg.icePorts, "ice-ports", cfg.icePorts, "UDP port range min-max for ICE")
	fs.StringVar(&cfg.proxy, "proxy", cfg.proxy, "HTTP/HTTPS proxy URL for signaling")
	fs.BoolVar(&cfg.keepProxy, "keep-proxy", cfg.keepProxy, "keep ambient proxy for signaling")
	fs.DurationVar(&cfg.keepalive, "keepalive", cfg.keepalive, "DataChannel keepalive interval")
	fs.IntVar(&cfg.maxPeers, "max-peers", cfg.maxPeers, "maximum concurrent peers on expose")
	fs.BoolVar(&cfg.onDemand, "on-demand", cfg.onDemand, "connect on-demand when a local client connects")
	fs.DurationVar(&cfg.idleTimeout, "idle-timeout", cfg.idleTimeout, "idle timeout for on-demand mode")
	fs.BoolVar(&cfg.daemon, "daemon", cfg.daemon, "run in background daemon mode")
	fs.BoolVar(&cfg.daemon, "d", cfg.daemon, "run in background daemon mode (shorthand)")
	fs.StringVar(&cfg.pidFile, "pidfile", cfg.pidFile, "PID file path")
	fs.StringVar(&cfg.logFile, "logfile", cfg.logFile, "rotating log file path")
	fs.IntVar(&cfg.logMaxMB, "log-max-mb", cfg.logMaxMB, "max log file size in MB before rotation")
	panelAddrAlias := ""
	controlAddrAlias := ""
	fs.StringVar(&cfg.statusAddr, "status-addr", cfg.statusAddr, "local HTTP status/control panel server address (optional, off by default)")
	fs.StringVar(&panelAddrAlias, "panel-addr", "", "alias for -status-addr")
	fs.StringVar(&controlAddrAlias, "control-addr", "", "alias for -status-addr")
	fs.BoolVar(&cfg.useQUIC, "quic", cfg.useQUIC, "use QUIC/Hysteria2 transport (set -quic=false for classic)")

	if err := fs.Parse(filteredArgs); err != nil {
		return cfg, err
	}

	if posTunnel == "" && fs.NArg() > 0 {
		posTunnel = fs.Arg(0)
	}

	if panelAddrAlias != "" {
		cfg.statusAddr = panelAddrAlias
	} else if controlAddrAlias != "" {
		cfg.statusAddr = controlAddrAlias
	}

	if transportAlias != "" {
		cfg.proto = transportAlias
	}
	if !cfg.useQUIC {
		// 旧开关 -quic=false 仍受支持, 但会覆盖 -proto; 显式提示一句, 免得新旧配置混用时莫名其妙变成 classic.
		if cfg.proto != "" && normalizeProto(cfg.proto) != "classic" {
			log.Printf("warning: -quic=false overrides -proto %q, forcing classic", cfg.proto)
		}
		cfg.proto = "classic"
	}
	proto, err := parseProto(cfg.proto)
	if err != nil {
		return cfg, err
	}
	cfg.proto = proto

	if stun != "" {
		cfg.stun = splitCSV(stun)
	}
	if turn != "" {
		cfg.turn = splitCSV(turn)
	}
	if nat1to1 != "" {
		cfg.nat1to1 = splitCSV(nat1to1)
	}
	cfg.brokers = splitCSV(cfg.broker)
	if len(cfg.brokers) == 0 {
		cfg.brokers = splitCSV(defaultBroker)
	}
	cfg.broker = cfg.brokers[0]

	if mode == "expose" {
		tunnelName := ""
		for _, v := range []string{posTunnel, flagID, flagName, flagPeer, envID, envName, envPeer} {
			if v != "" {
				tunnelName = v
				break
			}
		}
		if tunnelName != "" {
			cfg.id = tunnelName
			cfg.idExplicit = true
		} else {
			cfg.id = "wslssh-" + randHex(4)
			cfg.idExplicit = false
		}
	} else if mode == "connect" {
		targetPeer := ""
		customClientID := ""

		if posTunnel != "" {
			targetPeer = posTunnel
			if flagID != "" {
				customClientID = flagID
			} else if flagPeer != "" && flagPeer != posTunnel {
				targetPeer = flagPeer
			}
		} else if flagPeer != "" {
			targetPeer = flagPeer
			if flagID != "" {
				customClientID = flagID
			}
		} else if flagName != "" {
			targetPeer = flagName
			if flagID != "" {
				customClientID = flagID
			}
		} else if flagID != "" {
			// 在 connect 模式下单独传入 -id，直接作为目标隧道名称处理，消除记忆负担
			targetPeer = flagID
		} else {
			if envPeer != "" {
				targetPeer = envPeer
				if envID != "" && envID != envPeer {
					customClientID = envID
				}
			} else if envName != "" {
				targetPeer = envName
				if envID != "" && envID != envName {
					customClientID = envID
				}
			} else if envID != "" {
				targetPeer = envID
			}
		}

		if targetPeer == "" {
			return cfg, fmt.Errorf("connect: 请指定目标隧道名称 (-id, -peer, -name 或直接传参: p2ptun connect <隧道名>)")
		}
		cfg.peer = targetPeer

		if customClientID != "" {
			cfg.id = customClientID
			cfg.idExplicit = true
		} else {
			cfg.id = "phone-" + randHex(4)
			cfg.idExplicit = false
		}
	}

	if cfg.secret == "" {
		return cfg, fmt.Errorf("%s: -secret is required", mode)
	}
	if cfg.maxPeers <= 0 {
		cfg.maxPeers = 16
	}
	if cfg.bandwidthMbps <= 0 {
		cfg.bandwidthMbps = 50
	}

	// 提前校验端点格式: 否则错误会推迟到第一次真实连接时才暴露,
	// 而那时用户往往只看到 "dial tcp: address bad: missing port in address",
	// 很难定位到是最初的 -target / -listen 参数写错了.
	if err := validateEndpoint("target", cfg.target); err != nil {
		return cfg, err
	}
	if mode == "connect" {
		if err := validateEndpoint("listen", cfg.listen); err != nil {
			return cfg, err
		}
	}

	configuredProxy.Store(&cfg.proxy)
	keepAmbientProxy.Store(cfg.keepProxy)
	return cfg, nil
}

func splitCSV(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseICEServerEntry 支持解析带账号密码的 TURN URL:
//   - turn:user:pass@host:3478?transport=udp
//   - turns:user:pass@host:5349?transport=tcp
//   - user:pass@turn:host:3478
func parseICEServerEntry(raw string) webrtc.ICEServer {
	s := strings.TrimSpace(raw)
	for _, prefix := range []string{"turn:", "turns:"} {
		if strings.HasPrefix(strings.ToLower(s), prefix) {
			rest := s[len(prefix):]
			rest = strings.TrimPrefix(rest, "//")
			if at := strings.LastIndex(rest, "@"); at > 0 {
				userinfo := rest[:at]
				hostpart := rest[at+1:]
				user, pass := userinfo, ""
				if colon := strings.Index(userinfo, ":"); colon >= 0 {
					user = userinfo[:colon]
					pass = userinfo[colon+1:]
				}
				u, _ := url.QueryUnescape(user)
				p, _ := url.QueryUnescape(pass)
				return webrtc.ICEServer{
					URLs:           []string{prefix + hostpart},
					Username:       u,
					Credential:     p,
					CredentialType: webrtc.ICECredentialTypePassword,
				}
			}
		}
	}
	if at := strings.Index(s, "@"); at > 0 {
		credPart := s[:at]
		urlPart := s[at+1:]
		if strings.HasPrefix(strings.ToLower(urlPart), "turn:") || strings.HasPrefix(strings.ToLower(urlPart), "turns:") {
			user, pass := credPart, ""
			if colon := strings.Index(credPart, ":"); colon >= 0 {
				user = credPart[:colon]
				pass = credPart[colon+1:]
			}
			return webrtc.ICEServer{
				URLs:           []string{urlPart},
				Username:       user,
				Credential:     pass,
				CredentialType: webrtc.ICECredentialTypePassword,
			}
		}
	}
	return webrtc.ICEServer{URLs: []string{s}}
}

func (c config) iceServers() []webrtc.ICEServer {
	var servers []webrtc.ICEServer
	urls := c.stun
	if len(urls) == 0 {
		urls = splitCSV(defaultSTUN)
	}
	if !c.forceRelay && len(urls) > 0 {
		servers = append(servers, webrtc.ICEServer{URLs: urls})
	}
	for _, t := range c.turn {
		servers = append(servers, parseICEServerEntry(t))
	}
	return servers
}

// newPeerConn 使用 SettingEngine 构建针对多网络环境优化的 PeerConnection
func (c config) newPeerConn() (*webrtc.PeerConnection, error) {
	se := webrtc.SettingEngine{}
	se.SetICETimeouts(10*time.Second, 25*time.Second, 2*time.Second)

	if c.icePorts != "" {
		parts := strings.Split(c.icePorts, "-")
		if len(parts) == 2 {
			minP, err1 := strconv.ParseUint(strings.TrimSpace(parts[0]), 10, 16)
			maxP, err2 := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 16)
			if err1 == nil && err2 == nil && minP > 0 && maxP >= minP {
				_ = se.SetEphemeralUDPPortRange(uint16(minP), uint16(maxP))
			}
		}
	}
	if len(c.nat1to1) > 0 {
		se.SetNAT1To1IPs(c.nat1to1, webrtc.ICECandidateTypeHost)
	}

	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	wcfg := webrtc.Configuration{
		ICEServers: c.iceServers(),
	}
	if c.forceRelay && len(c.turn) > 0 {
		wcfg.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	return api.NewPeerConnection(wcfg)
}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func backoffDelay(attempt int, base, max time.Duration) time.Duration {
	if attempt <= 0 {
		return base
	}
	shift := attempt
	if shift > 6 {
		shift = 6
	}
	d := base * time.Duration(1<<shift)
	if d > max {
		d = max
	}
	if jitterMax := int64(d / 4); jitterMax > 0 {
		if n, err := rand.Int(rand.Reader, big.NewInt(jitterMax)); err == nil {
			d += time.Duration(n.Int64())
		}
	}
	return d
}

func sleepOrStop(d time.Duration, stop <-chan struct{}) bool {
	if d <= 0 {
		select {
		case <-stop:
			return false
		default:
			return true
		}
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-stop:
		return false
	case <-t.C:
		return true
	}
}

// ---- shared SDP/ICE candidate state (buffers candidates until remote desc is set) ----

type sdpState struct {
	mu        sync.Mutex
	remoteSet bool
	pending   []webrtc.ICECandidateInit
}

func (s *sdpState) onCandidate(pc *webrtc.PeerConnection, init webrtc.ICECandidateInit) {
	if init.Candidate == "" {
		return
	}
	s.mu.Lock()
	if !s.remoteSet {
		s.pending = append(s.pending, init)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if err := pc.AddICECandidate(init); err != nil {
		log.Printf("addIceCandidate: %v", err)
	}
}

func (s *sdpState) onRemoteSet(pc *webrtc.PeerConnection) {
	s.mu.Lock()
	toAdd := s.pending
	s.pending = nil
	s.remoteSet = true
	s.mu.Unlock()
	for _, c := range toAdd {
		if c.Candidate == "" {
			continue
		}
		if err := pc.AddICECandidate(c); err != nil {
			log.Printf("addIceCandidate(queued): %v", err)
		}
	}
}

func (s *sdpState) remoteLocked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.remoteSet
}

func candToPJ(c webrtc.ICECandidateInit) pjIce {
	return pjIce{
		Candidate:        c.Candidate,
		SDPMid:           str(c.SDPMid),
		SDPMLineIndex:    u16(c.SDPMLineIndex),
		UsernameFragment: str(c.UsernameFragment),
	}
}

func pjToCand(c pjIce) webrtc.ICECandidateInit {
	init := webrtc.ICECandidateInit{Candidate: c.Candidate}
	if c.SDPMid != "" {
		mid := c.SDPMid
		init.SDPMid = &mid
	}
	ml := c.SDPMLineIndex
	init.SDPMLineIndex = &ml
	if c.UsernameFragment != "" {
		ufrag := c.UsernameFragment
		init.UsernameFragment = &ufrag
	}
	return init
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
func u16(p *uint16) uint16 {
	if p == nil {
		return 0
	}
	return *p
}

// ============================================================================
// expose (runs next to the TCP service, supports persistent signaling +
//         concurrent multi-peer sessions + Native UDP Hysteria2 / QUIC)
// ============================================================================

func runExpose(args []string) {
	cfg, err := parseConfig(args, "expose")
	if err != nil {
		log.Fatalf("%v", err)
	}
	_, cleanup, err := maybeDaemonize(&cfg)
	if err != nil {
		log.Fatalf("expose daemon init: %v", err)
	}
	defer cleanup()

	stop := make(chan struct{})
	var stopOnce sync.Once
	closeStop := func() { stopOnce.Do(func() { close(stop) }) }

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	waitFirstDNSProbe(400 * time.Millisecond)
	mgr := newExposeManager(cfg, stop)
	globalStats.mode = "expose"
	globalStats.peerID = cfg.id
	globalStats.targetOrLis = cfg.target
	globalStats.setTransport(cfg.effectiveProto(), "")
	globalStats.setTriggerReconnect(mgr.forceSignalingReconnect)

	if cfg.statusAddr != "" {
		if _, err := startStatusServer(cfg.statusAddr, stop, closeStop); err != nil {
			log.Printf("expose: status server warning: %v", err)
		}
	}

	go func() {
		for sig := range sigCh {
			if sig == syscall.SIGHUP {
				log.Printf("expose: received SIGHUP, refreshing signaling connection")
				mgr.forceSignalingReconnect()
				continue
			}
			log.Printf("expose: received %v, shutting down gracefully...", sig)
			closeStop()
			return
		}
	}()

	go watchNetworkChanges(stop, 5*time.Second, func(oldFP, newFP string) {
		log.Printf("expose: local network changed (%s -> %s), refreshing signaling", oldFP, newFP)
		mgr.forceSignalingReconnect()
	})

	mgr.run()
}

// exposeSession 代表来自某个远端客户端的一条独立隧道会话
type exposeSession struct {
	key      string
	peer     string
	connID   string
	cfg      config
	pc       *webrtc.PeerConnection
	sdp      *sdpState
	reg      *streamReg
	ctx      context.Context
	cancel   context.CancelFunc
	trMu     sync.Mutex
	tr       *transport
	dcOpened atomic.Bool
	closed   atomic.Bool
	done     chan struct{}
	once     sync.Once
	onDone   func(*exposeSession)
}

func (es *exposeSession) close() {
	es.once.Do(func() {
		es.closed.Store(true)
		if es.cancel != nil {
			es.cancel()
		}
		close(es.done)
		es.trMu.Lock()
		tr := es.tr
		es.trMu.Unlock()
		if tr != nil {
			tr.closeNoNotify()
		}
		if es.reg != nil {
			es.reg.closeAll()
		}
		if es.pc != nil {
			_ = es.pc.Close()
		}
		if es.onDone != nil {
			es.onDone(es)
		}
	})
}

type exposeManager struct {
	cfg      config
	stop     <-chan struct{}
	mu       sync.Mutex
	sc       *signalingClient
	sessions map[string]*exposeSession
	reconnCh chan struct{}
}

func newExposeManager(cfg config, stop <-chan struct{}) *exposeManager {
	return &exposeManager{
		cfg:      cfg,
		stop:     stop,
		sessions: make(map[string]*exposeSession),
		reconnCh: make(chan struct{}, 1),
	}
}

func (m *exposeManager) forceSignalingReconnect() {
	select {
	case m.reconnCh <- struct{}{}:
	default:
	}
	m.mu.Lock()
	sc := m.sc
	m.mu.Unlock()
	if sc != nil {
		sc.shutdown()
	}
}

func (m *exposeManager) getSc() *signalingClient {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sc
}

func (m *exposeManager) closeAllSessions(notifyLeave bool) {
	m.mu.Lock()
	sc := m.sc
	list := make([]*exposeSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.sessions = make(map[string]*exposeSession)
	m.mu.Unlock()
	globalStats.activePeers.Store(0)
	for _, s := range list {
		if notifyLeave && sc != nil {
			sc.sendLeave(s.peer, s.connID)
		}
		s.close()
	}
}

func (m *exposeManager) removeSession(sess *exposeSession) {
	m.mu.Lock()
	if cur, ok := m.sessions[sess.key]; ok && cur == sess {
		delete(m.sessions, sess.key)
	}
	n := len(m.sessions)
	m.mu.Unlock()
	globalStats.activePeers.Store(int64(n))
}

func (m *exposeManager) run() {
	log.Printf("expose: starting (id=%s, target=%s, proto=%s, bandwidth=%dMbps, broker=%s, max_peers=%d)",
		m.cfg.id, m.cfg.target, m.cfg.effectiveProto(), m.cfg.bandwidthMbps, strings.Join(m.cfg.brokers, ","), m.cfg.maxPeers)
	defer m.closeAllSessions(true)

	attempt := 0
	for {
		select {
		case <-m.stop:
			return
		default:
		}

		started := time.Now()
		err := m.runSignalingLoop()
		globalStats.signalingUp.Store(false)
		if err != nil {
			globalStats.setError(err)
		}

		select {
		case <-m.stop:
			return
		default:
		}

		if time.Since(started) > 30*time.Second {
			attempt = 0
		}

		wait := backoffDelay(attempt, 1*time.Second, 15*time.Second)
		if errors.Is(err, errIDTaken) {
			wait = backoffDelay(attempt+2, 2*time.Second, 20*time.Second)
		}
		attempt++
		globalStats.reconnects.Add(1)
		log.Printf("expose: signaling disconnected: %v (reconnecting in %v...)", err, wait.Round(100*time.Millisecond))

		select {
		case <-m.stop:
			return
		case <-m.reconnCh:
			attempt = 0
		case <-time.After(wait):
		}
	}
}

func (m *exposeManager) runSignalingLoop() error {
	token := randHex(12)
	sigLost := make(chan error, 1)

	ctx, cancel := contextWithStops(m.stop, nil)
	defer cancel()

	sc, err := dialSignalingAny(
		ctx,
		m.cfg.brokers,
		m.cfg.key,
		m.cfg.id,
		token,
		func(typ, src string, sig pjSignal) {
			m.handleSignal(typ, src, sig)
		},
		func(err error) {
			select {
			case sigLost <- err:
			default:
			}
		},
	)
	if err != nil {
		return err
	}

	m.mu.Lock()
	m.sc = sc
	m.mu.Unlock()
	defer func() {
		sc.shutdown()
		m.mu.Lock()
		if m.sc == sc {
			m.sc = nil
		}
		m.mu.Unlock()
	}()

	globalStats.signalingUp.Store(true)
	globalStats.currentBroker.Store(sc.broker)
	log.Printf("expose: signaling connected (id=%s, broker=%s)", m.cfg.id, sc.broker)
	if ep, perr := parseEndpoint("target", m.cfg.target); perr == nil && ep.isIPC() {
		log.Printf("expose: 提示 (client connect command) ➔ p2ptun connect %s -secret <SECRET> -listen 127.0.0.1:2222 -proto %s -bandwidth %d  (目标 IPC 端点: %s)",
			m.cfg.id, m.cfg.effectiveProto(), m.cfg.bandwidthMbps, m.cfg.target)
	} else {
		defPort := portOf(m.cfg.target)
		if defPort == "" {
			defPort = "1080"
		}
		log.Printf("expose: 提示 (client connect command) ➔ p2ptun connect %s -secret <SECRET> -listen 127.0.0.1:%s -proto %s -bandwidth %d",
			m.cfg.id, defPort, m.cfg.effectiveProto(), m.cfg.bandwidthMbps)
	}

	select {
	case <-m.stop:
		m.closeAllSessions(true)
		return nil
	case <-m.reconnCh:
		return fmt.Errorf("manual or network-change signaling refresh")
	case err := <-sigLost:
		return err
	}
}

func sessionKey(peer, connID string) string {
	if connID == "" {
		return peer + "/default"
	}
	return peer + "/" + connID
}

func (m *exposeManager) findSession(peer, connID string) *exposeSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	if connID != "" {
		if s, ok := m.sessions[sessionKey(peer, connID)]; ok {
			return s
		}
	}
	var match *exposeSession
	for _, s := range m.sessions {
		if s.peer == peer {
			if match != nil {
				return nil
			}
			match = s
		}
	}
	return match
}

func (m *exposeManager) handleSignal(typ, src string, sig pjSignal) {
	switch typ {
	case pjOffer:
		if sig.Metadata != m.cfg.secret {
			log.Printf("expose: rejected call from %s: bad secret", src)
			if sc := m.getSc(); sc != nil {
				sc.sendLeave(src, sig.ConnectionID)
			}
			return
		}
		m.acceptOffer(src, sig)

	case pjCandidate:
		if sess := m.findSession(src, sig.ConnectionID); sess != nil {
			sess.sdp.onCandidate(sess.pc, pjToCand(sig.Candidate))
		}

	case pjLeave:
		if sess := m.findSession(src, sig.ConnectionID); sess != nil {
			log.Printf("expose: client %s disconnected (conn=%s)", src, sig.ConnectionID)
			sess.close()
		}
	}
}

func (m *exposeManager) acceptOffer(src string, sig pjSignal) {
	key := sessionKey(src, sig.ConnectionID)

	var stale []*exposeSession
	m.mu.Lock()
	for k, existing := range m.sessions {
		if k == key || (existing.peer == src && (!existing.dcOpened.Load() ||
			existing.pc.ConnectionState() != webrtc.PeerConnectionStateConnected)) {
			stale = append(stale, existing)
			delete(m.sessions, k)
		}
	}
	if len(m.sessions) >= m.cfg.maxPeers {
		for k, existing := range m.sessions {
			if existing.peer == src || existing.pc.ConnectionState() != webrtc.PeerConnectionStateConnected {
				stale = append(stale, existing)
				delete(m.sessions, k)
				break
			}
		}
	}
	if len(m.sessions) >= m.cfg.maxPeers {
		m.mu.Unlock()
		log.Printf("expose: max peers reached (%d), rejecting %s", m.cfg.maxPeers, src)
		return
	}
	m.mu.Unlock()

	for _, old := range stale {
		log.Printf("expose: replacing existing session for %s (%s)", src, old.key)
		old.close()
	}

	pc, err := m.cfg.newPeerConn()
	if err != nil {
		log.Printf("expose: newPeerConn for %s: %v", src, err)
		return
	}

	sessCtx, sessCancel := context.WithCancel(context.Background())
	sess := &exposeSession{
		key:    key,
		peer:   src,
		connID: sig.ConnectionID,
		cfg:    m.cfg,
		pc:     pc,
		sdp:    &sdpState{},
		reg:    newStreamReg(),
		ctx:    sessCtx,
		cancel: sessCancel,
		done:   make(chan struct{}),
		onDone: m.removeSession,
	}

	m.mu.Lock()
	m.sessions[key] = sess
	peerCount := len(m.sessions)
	m.mu.Unlock()
	globalStats.activePeers.Store(int64(peerCount))

	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() == controlDataChannelLabel {
			log.Printf("expose: [%s] control channel opened (label=%s)", key, dc.Label())
			sess.dcOpened.Store(true)
			msgCh, openCh := wireControlChannel(dc)
			dc.OnClose(func() {
				sess.close()
			})
			go runNativeUDPExposeWithChan(sess.ctx, m.cfg, dc, sess.close, msgCh, openCh)
			return
		}
		dc.OnOpen(func() {
			log.Printf("expose: [%s] datachannel open (label=%s)", key, dc.Label())
			sess.dcOpened.Store(true)
			if dc.Label() == quicDataChannelLabel {
				go runQUICExpose(m.cfg, sess, dc)
				return
			}
			t := newTransport(dc, func(t *transport) frameHandler {
				return func(typ uint8, id uint32, payload []byte) {
					if sess.closed.Load() {
						return
					}
					handleFrameExpose(m.cfg, sess.reg, t, sess.ctx, typ, id, payload)
				}
			}, sess.close)
			t.startKeepalive(m.cfg.keepalive)
			sess.trMu.Lock()
			sess.tr = t
			sess.trMu.Unlock()
		})
	})

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || sess.closed.Load() {
			return
		}
		sc := m.getSc()
		if sc == nil {
			return
		}
		_ = sc.sendSignal(pjCandidate, src, pjSignal{
			Type:         "data",
			ConnectionID: sig.ConnectionID,
			Candidate:    candToPJ(c.ToJSON()),
		})
	})

	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("expose: [%s] pc state=%s", key, st)
		switch st {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			sess.close()
		case webrtc.PeerConnectionStateDisconnected:
			go func() {
				if !sleepOrStop(12*time.Second, sess.done) {
					return
				}
				if pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					log.Printf("expose: [%s] ICE disconnected >12s, closing session", key)
					sess.close()
				}
			}()
		}
	})

	go func() {
		if !sleepOrStop(25*time.Second, sess.done) {
			return
		}
		if !sess.dcOpened.Load() {
			log.Printf("expose: [%s] datachannel not opened within 25s (pc=%s), cleaning up session",
				key, pc.ConnectionState())
			sess.close()
		}
	}()

	log.Printf("expose: incoming offer from %s (conn=%s, peers=%d)", src, sig.ConnectionID, peerCount)
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: sig.SDP.SDP}); err != nil {
		log.Printf("expose: [%s] setRemoteDescription: %v", key, err)
		sess.close()
		return
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		log.Printf("expose: [%s] createAnswer: %v", key, err)
		sess.close()
		return
	}
	if err := pc.SetLocalDescription(answer); err != nil {
		log.Printf("expose: [%s] setLocalDescription: %v", key, err)
		sess.close()
		return
	}
	sc := m.getSc()
	if sc == nil {
		sess.close()
		return
	}
	if err := sc.sendSignal(pjAnswer, src, pjSignal{
		Type:         "data",
		ConnectionID: sig.ConnectionID,
		SDP:          pjSDP{Type: "answer", SDP: answer.SDP},
	}); err != nil {
		log.Printf("expose: [%s] send ANSWER: %v", key, err)
		sess.close()
		return
	}
	sess.sdp.onRemoteSet(pc)
}

func handleFrameExpose(cfg config, reg *streamReg, tr *transport, sessCtx context.Context, typ uint8, id uint32, payload []byte) {
	if sessCtx == nil {
		sessCtx = context.Background()
	}
	switch typ {
	case frameSyn:
		if reg.count() >= maxStreamsPerSession {
			log.Printf("expose: too many streams (%d), rejecting SYN id=%d", reg.count(), id)
			_ = tr.send(frameRst, id, nil)
			return
		}
		st := newStream(id, nil)
		reg.add(st)
		go func() {
			dialCtx, cancel := context.WithCancel(sessCtx)
			defer cancel()
			watched := make(chan struct{})
			go func() {
				select {
				case <-st.stopped:
					cancel()
				case <-watched:
				}
			}()
			conn, err := dialEndpoint(dialCtx, cfg.target)
			close(watched)
			if err != nil {
				log.Printf("expose: dial %s: %v", cfg.target, err)
				_ = tr.send(frameRst, id, nil)
				st.stop()
				reg.remove(id)
				return
			}
			if !st.attachConn(conn) {
				reg.remove(id)
				return
			}
			cleanup := func() { reg.remove(id) }
			go connToDC(conn, id, st, func(tt uint8, p []byte) error {
				return tr.send(tt, id, p)
			}, cleanup)
			go dcToConn(conn, st, func() {
				_ = tr.send(frameRst, id, nil)
			}, cleanup)
		}()
	case frameData:
		st := reg.get(id)
		if st == nil {
			return
		}
		if !st.enqueue(payload) {
			_ = tr.send(frameRst, id, nil)
			reg.remove(id)
		}
	case frameFin:
		if st := reg.get(id); st != nil {
			st.halfClose()
		}
	case frameRst:
		if st := reg.remove(id); st != nil {
			st.stop()
		}
	}
}

// ============================================================================
// connect (runs on the remote client side, e.g. Termux / laptop)
// ============================================================================

type pendingConn struct {
	conn     net.Conn
	accepted time.Time
}

func runConnect(args []string) {
	cfg, err := parseConfig(args, "connect")
	if err != nil {
		log.Fatalf("%v", err)
	}
	_, cleanup, err := maybeDaemonize(&cfg)
	if err != nil {
		log.Fatalf("connect daemon init: %v", err)
	}
	defer cleanup()

	lis, err := listenEndpoint(cfg.listen)
	if err != nil {
		log.Fatalf("connect: listen %s: %v", cfg.listen, err)
	}
	defer lis.Close()
	// 使用实际监听地址而不是配置串: -listen 127.0.0.1:0 时内核会分配真实端口,
	// 若照抄配置串, 打印出来的连接命令会变成 127.0.0.1:0 这种无效提示.
	actualListen := lis.Addr().String()

	// 启动摘要放在 listen 之后, 这样 -listen :0 时打的是真实端口而不是 ":0".
	log.Printf("connect: starting (id=%s, peer=%s, listen=%s, proto=%s, bandwidth=%dMbps, brokers=%s, on_demand=%v)",
		cfg.id, cfg.peer, actualListen, cfg.effectiveProto(), cfg.bandwidthMbps, strings.Join(cfg.brokers, ","), cfg.onDemand)
	if ep, perr := parseEndpoint("listen", cfg.listen); perr == nil && ep.isIPC() {
		log.Printf("connect: listening on %s (提示: 本地 IPC 端点已就绪)", actualListen)
	} else {
		portStr := portOf(actualListen)
		tipStr := fmt.Sprintf("代理测试: curl -x http://127.0.0.1:%s -I https://www.google.com", portStr)
		if portStr == "22" || portStr == "2222" {
			tipStr = fmt.Sprintf("SSH 命令: ssh -p %s user@127.0.0.1", portStr)
		}
		log.Printf("connect: listening on %s (提示: %s)", actualListen, tipStr)
	}

	stop := make(chan struct{})
	var stopOnce sync.Once
	closeStop := func() { stopOnce.Do(func() { close(stop) }) }

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	waitFirstDNSProbe(400 * time.Millisecond)
	globalStats.mode = "connect"
	globalStats.peerID = cfg.id
	globalStats.remotePeer = cfg.peer
	globalStats.targetOrLis = actualListen
	globalStats.setTransport(cfg.effectiveProto(), "")

	connCh := make(chan pendingConn, 128)
	wakeCh := make(chan struct{}, 1)
	reconnCh := make(chan struct{}, 1)

	var activeSessMu sync.Mutex
	var activeSess *tunnelSess
	forceReconnect := func() {
		select {
		case reconnCh <- struct{}{}:
		default:
		}
		activeSessMu.Lock()
		s := activeSess
		activeSessMu.Unlock()
		if s != nil {
			s.cancelFn()
		}
	}
	globalStats.setTriggerReconnect(forceReconnect)

	shutdown := func() {
		closeStop()
		_ = lis.Close()
		activeSessMu.Lock()
		s := activeSess
		activeSessMu.Unlock()
		if s != nil {
			s.cancelFn()
		}
	}

	if cfg.statusAddr != "" {
		if _, err := startStatusServer(cfg.statusAddr, stop, shutdown); err != nil {
			log.Printf("connect: status server warning: %v", err)
		}
	}

	go func() {
		for sig := range sigCh {
			if sig == syscall.SIGHUP {
				log.Printf("connect: received SIGHUP, triggering fast reconnect")
				forceReconnect()
				continue
			}
			log.Printf("connect: received %v, shutting down gracefully...", sig)
			shutdown()
			return
		}
	}()

	go watchNetworkChanges(stop, 5*time.Second, func(oldFP, newFP string) {
		log.Printf("connect: network interface changed (%s -> %s), triggering fast reconnect...", oldFP, newFP)
		forceReconnect()
	})

	go func() {
		for {
			c, err := lis.Accept()
			if err != nil {
				select {
				case <-stop:
					return
				default:
					log.Printf("connect: accept: %v", err)
					return
				}
			}
			tuneTCPConn(c)
			select {
			case connCh <- pendingConn{conn: c, accepted: time.Now()}:
				select {
				case wakeCh <- struct{}{}:
				default:
				}
			default:
				_ = c.Close()
			}
		}
	}()

	attempt := 0
	for {
		select {
		case <-stop:
			return
		default:
		}

		if cfg.onDemand && len(connCh) == 0 {
			select {
			case <-wakeCh:
			default:
			}
			if len(connCh) == 0 {
				log.Printf("connect: on-demand mode idle, waiting for local connection on %s...", cfg.listen)
				select {
				case <-stop:
					return
				case <-wakeCh:
					log.Printf("connect: local connection arrived, waking up tunnel...")
				}
			}
		}

		sess := newTunnelSess(cfg, connCh, cfg.peer, stop)
		activeSessMu.Lock()
		activeSess = sess
		activeSessMu.Unlock()

		err := sess.run()
		wasReady := sess.wasReady.Load()
		idleClosed := sess.idleClosed.Load()
		sess.teardown()

		activeSessMu.Lock()
		if activeSess == sess {
			activeSess = nil
		}
		activeSessMu.Unlock()

		select {
		case <-stop:
			return
		default:
		}

		if idleClosed && cfg.onDemand {
			attempt = 0
			continue
		}

		if err != nil {
			globalStats.setError(err)
		}

		if errors.Is(err, errIDTaken) && !cfg.idExplicit {
			cfg.id = "phone-" + randHex(4)
			globalStats.peerID = cfg.id
			log.Printf("connect: peer id taken, rotated client id to %s", cfg.id)
			attempt = 0
			continue
		}

		var wait time.Duration
		if wasReady {
			attempt = 0
			wait = 400 * time.Millisecond
		} else {
			wait = backoffDelay(attempt, 1*time.Second, 15*time.Second)
			if errors.Is(err, errIDTaken) {
				wait = backoffDelay(attempt+2, 2*time.Second, 20*time.Second)
			}
			attempt++
		}
		globalStats.reconnects.Add(1)
		log.Printf("connect: session ended: %v (retry in %v)", err, wait.Round(100*time.Millisecond))

		select {
		case <-stop:
			return
		case <-reconnCh:
			attempt = 0
		case <-time.After(wait):
		}
	}
}

func portOf(addr string) string {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return p
}

// validateEndpoint 校验端点. 只按地址本身推断: host:port 走 TCP (端口允许为 0,
// 由内核分配), 其余按平台 IPC 规则校验 (Unix socket 路径 / Windows 命名管道).
func validateEndpoint(flagName, addr string) error {
	_, err := parseEndpoint(flagName, addr)
	return err
}

type tunnelSess struct {
	cfg        config
	connCh     chan pendingConn
	peer       string
	connID     string
	token      string
	pc         *webrtc.PeerConnection
	scMu       sync.Mutex
	sc         *signalingClient
	trMu       sync.Mutex
	tr         *transport
	hy2Mu      sync.Mutex
	hy2Client  hyClient.Client
	quicMu     sync.Mutex
	quicConn   *quic.Conn
	ctx        context.Context
	ctxCancel  context.CancelFunc
	trReady    chan struct{}
	readyOnce  sync.Once
	wasReady   atomic.Bool
	idleClosed atomic.Bool
	lastActive atomic.Int64
	reg        *streamReg
	cancel     chan struct{}
	stop       <-chan struct{}
	once       sync.Once
}

func newTunnelSess(cfg config, connCh chan pendingConn, peer string, stop ...<-chan struct{}) *tunnelSess {
	var stopCh <-chan struct{}
	if len(stop) > 0 {
		stopCh = stop[0]
	}
	cancelCh := make(chan struct{})
	ctx, cancelFn := contextWithStops(stopCh, cancelCh)
	s := &tunnelSess{
		cfg:       cfg,
		connCh:    connCh,
		peer:      peer,
		connID:    "p2p-" + randHex(6),
		token:     randHex(12),
		trReady:   make(chan struct{}),
		reg:       newStreamReg(),
		cancel:    cancelCh,
		stop:      stopCh,
		ctx:       ctx,
		ctxCancel: cancelFn,
	}
	s.lastActive.Store(time.Now().UnixNano())
	return s
}

func (s *tunnelSess) setSc(sc *signalingClient) {
	s.scMu.Lock()
	s.sc = sc
	s.scMu.Unlock()
}

func (s *tunnelSess) getSc() *signalingClient {
	s.scMu.Lock()
	defer s.scMu.Unlock()
	return s.sc
}

func (s *tunnelSess) cancelFn() {
	s.once.Do(func() {
		close(s.cancel)
		if s.ctxCancel != nil {
			s.ctxCancel()
		}
	})
}

func (s *tunnelSess) run() error {
	pc, err := s.cfg.newPeerConn()
	if err != nil {
		return err
	}
	s.pc = pc
	sdp := &sdpState{}

	proto := s.cfg.effectiveProto()
	var dc *webrtc.DataChannel
	var ctrlMsgCh <-chan webrtc.DataChannelMessage
	var ctrlOpenCh <-chan struct{}

	switch proto {
	case "hy2", "quic":
		dc, err = pc.CreateDataChannel(controlDataChannelLabel, &webrtc.DataChannelInit{Ordered: boolPtr(true)})
		if err == nil {
			ctrlMsgCh, ctrlOpenCh = wireControlChannel(dc, func() {
				log.Printf("connect: control channel opened (conn=%s, label=%s)", s.connID, dc.Label())
				s.lastActive.Store(time.Now().UnixNano())
				go runNativeUDPConnectWithChan(s, dc, ctrlMsgCh, ctrlOpenCh)
			})
		}
	case "dc-quic":
		ordered := false
		maxRetransmits := uint16(0)
		dc, err = pc.CreateDataChannel(quicDataChannelLabel, &webrtc.DataChannelInit{
			Ordered:        &ordered,
			MaxRetransmits: &maxRetransmits,
		})
	default:
		dc, err = pc.CreateDataChannel("p2ptun", &webrtc.DataChannelInit{Ordered: boolPtr(true)})
	}
	if err != nil {
		return err
	}

	if proto != "hy2" && proto != "quic" {
		dc.OnOpen(func() {
			log.Printf("connect: datachannel open (conn=%s, label=%s)", s.connID, dc.Label())
			s.lastActive.Store(time.Now().UnixNano())
			if dc.Label() == quicDataChannelLabel {
				go runQUICConnect(s, dc)
				return
			}
			s.wasReady.Store(true)
			globalStats.activePeers.Store(1)
			t := newTransport(dc, func(t *transport) frameHandler {
				return func(typ uint8, id uint32, payload []byte) {
					s.lastActive.Store(time.Now().UnixNano())
					handleFrameConnect(s.reg, t, typ, id, payload)
				}
			}, s.cancelFn)
			t.startKeepalive(s.cfg.keepalive)
			s.trMu.Lock()
			s.tr = t
			s.trMu.Unlock()
			s.readyOnce.Do(func() { close(s.trReady) })
		})
	}
	dc.OnClose(func() { s.cancelFn() })

	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			return
		}
		sc := s.getSc()
		if sc == nil {
			return
		}
		_ = sc.sendSignal(pjCandidate, s.peer, pjSignal{
			Type:         "data",
			ConnectionID: s.connID,
			Candidate:    candToPJ(c.ToJSON()),
		})
	})
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		log.Printf("connect: pc state=%s (conn=%s)", st, s.connID)
		switch st {
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			s.cancelFn()
		case webrtc.PeerConnectionStateDisconnected:
			go func() {
				if !sleepOrStop(10*time.Second, s.cancel) {
					return
				}
				if pc.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
					log.Printf("connect: ICE disconnected >10s, restarting session")
					s.cancelFn()
				}
			}()
		}
	})
	go func() {
		if !sleepOrStop(20*time.Second, s.cancel) {
			return
		}
		if !s.wasReady.Load() {
			log.Printf("connect: tunnel not ready after 20s (pc=%s), restarting session", pc.ConnectionState())
			s.cancelFn()
		}
	}()

	if s.cfg.onDemand && s.cfg.idleTimeout > 0 {
		go func() {
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-s.cancel:
					return
				case <-ticker.C:
					if s.wasReady.Load() && s.reg.count() == 0 {
						idle := time.Since(time.Unix(0, s.lastActive.Load()))
						if idle >= s.cfg.idleTimeout {
							log.Printf("connect: on-demand tunnel idle for %v, hibernating", idle.Round(time.Second))
							s.idleClosed.Store(true)
							s.cancelFn()
							return
						}
					}
				}
			}
		}()
	}

	ctx, cancel := contextWithStops(s.cancel, s.stop)
	defer cancel()

	sc, err := dialSignalingAny(ctx, s.cfg.brokers, s.cfg.key, s.cfg.id, s.token, func(typ, src string, sig pjSignal) {
		s.onSignal(typ, src, sig, sdp)
	}, func(err error) {
		if s.wasReady.Load() {
			log.Printf("connect: signaling ws closed (%v), keeping active P2P tunnel alive", err)
			globalStats.signalingUp.Store(false)
			return
		}
		log.Printf("connect: signaling closed before P2P ready: %v", err)
		s.cancelFn()
	})
	if err != nil {
		return err
	}
	s.setSc(sc)
	globalStats.signalingUp.Store(true)
	globalStats.currentBroker.Store(sc.broker)
	defer func() {
		globalStats.signalingUp.Store(false)
		sc.shutdown()
	}()

	log.Printf("connect: signaling connected (%s), calling peer %s (conn=%s)...", sc.broker, s.peer, s.connID)
	offer, err := pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := pc.SetLocalDescription(offer); err != nil {
		return err
	}
	reliable := true
	if err := sc.sendSignal(pjOffer, s.peer, pjSignal{
		SDP:           pjSDP{Type: "offer", SDP: offer.SDP},
		Type:          "data",
		ConnectionID:  s.connID,
		Label:         "p2ptun",
		Metadata:      s.cfg.secret,
		Reliable:      &reliable,
		Serialization: "default",
	}); err != nil {
		return err
	}

	go s.acceptLoop()
	select {
	case <-s.cancel:
		return fmt.Errorf("session over")
	case <-s.stop:
		return nil
	}
}

func (s *tunnelSess) onSignal(typ, src string, sig pjSignal, sdp *sdpState) {
	if src != "" && src != s.peer {
		return
	}
	if sig.ConnectionID != "" && sig.ConnectionID != s.connID {
		return
	}
	switch typ {
	case pjAnswer:
		if sdp.remoteLocked() {
			return
		}
		log.Printf("connect: received answer from %s (conn=%s)", src, s.connID)
		if err := s.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: sig.SDP.SDP}); err != nil {
			log.Printf("connect: setRemoteDescription: %v", err)
			s.cancelFn()
			return
		}
		sdp.onRemoteSet(s.pc)
	case pjCandidate:
		sdp.onCandidate(s.pc, pjToCand(sig.Candidate))
	case pjLeave:
		log.Printf("connect: peer %s sent LEAVE (conn=%s)", src, sig.ConnectionID)
		s.cancelFn()
	}
}

func (s *tunnelSess) acceptLoop() {
	select {
	case <-s.trReady:
	case <-s.cancel:
		return
	case <-s.stop:
		return
	}

	for {
		select {
		case <-s.cancel:
			return
		case <-s.stop:
			return
		case item := <-s.connCh:
			if item.conn == nil {
				return
			}
			if !item.accepted.IsZero() && time.Since(item.accepted) > 30*time.Second {
				_ = item.conn.Close()
				continue
			}
			s.registerPendingConn(item)
		}
	}
}

func (s *tunnelSess) requeue(item pendingConn) {
	select {
	case s.connCh <- item:
	default:
		_ = item.conn.Close()
	}
}

// registerConn 兼容直接传入 net.Conn 的调用方 (如 native_udp_test.go)
func (s *tunnelSess) registerConn(c net.Conn) {
	s.registerPendingConn(pendingConn{conn: c, accepted: time.Now()})
}

func (s *tunnelSess) registerPendingConn(item pendingConn) {
	select {
	case <-s.trReady:
	case <-s.cancel:
		_ = item.conn.Close()
		return
	}

	proto := s.cfg.effectiveProto()
	touchActive := func() {
		s.lastActive.Store(time.Now().UnixNano())
	}

	if proto == "hy2" {
		s.hy2Mu.Lock()
		client := s.hy2Client
		s.hy2Mu.Unlock()
		if client == nil {
			s.requeue(item)
			s.cancelFn()
			return
		}
		if s.reg.count() >= maxStreamsPerSession {
			_ = item.conn.Close()
			return
		}
		id := s.reg.allocID()
		marker := newStream(id, nil)
		s.reg.add(marker)
		touchActive()

		go func(c net.Conn, streamID uint32) {
			defer func() {
				s.reg.remove(streamID)
				marker.stop()
				_ = c.Close()
			}()
			targetStream, err := client.TCP("target")
			if err != nil {
				log.Printf("connect: hy2 open stream failed: %v", err)
				return
			}
			defer targetStream.Close()
			tuneTCPConn(c)
			pipeBidirectional(c, targetStream, touchActive)
		}(item.conn, id)
		return
	}

	if proto == "quic" || proto == "dc-quic" {
		s.quicMu.Lock()
		qConn := s.quicConn
		s.quicMu.Unlock()
		if qConn == nil {
			s.requeue(item)
			s.cancelFn()
			return
		}
		if s.reg.count() >= maxStreamsPerSession {
			_ = item.conn.Close()
			return
		}
		id := s.reg.allocID()
		marker := newStream(id, nil)
		s.reg.add(marker)
		touchActive()

		go func(c net.Conn, streamID uint32) {
			defer func() {
				s.reg.remove(streamID)
				marker.stop()
				_ = c.Close()
			}()
			dialCtx := s.ctx
			if dialCtx == nil {
				dialCtx = context.Background()
			}
			dctx, cancel := context.WithTimeout(dialCtx, 10*time.Second)
			qStream, err := qConn.OpenStreamSync(dctx)
			cancel()
			if err != nil {
				log.Printf("connect: quic open stream failed: %v", err)
				return
			}
			defer qStream.Close()
			tuneTCPConn(c)
			pipeBidirectional(c, qStream, touchActive)
		}(item.conn, id)
		return
	}

	s.trMu.Lock()
	tr := s.tr
	s.trMu.Unlock()
	if tr == nil {
		s.requeue(item)
		s.cancelFn()
		return
	}
	if s.reg.count() >= maxStreamsPerSession {
		log.Printf("connect: too many streams (%d), closing local conn", s.reg.count())
		_ = item.conn.Close()
		return
	}

	c := item.conn
	id := s.reg.allocID()
	st := newStream(id, c)
	s.reg.add(st)

	if err := tr.send(frameSyn, id, nil); err != nil {
		log.Printf("connect: SYN failed: %v, re-queueing connection", err)
		s.reg.remove(id)
		s.requeue(item)
		s.cancelFn()
		return
	}

	touchActive()
	cleanup := func() { s.reg.remove(id) }
	go connToDC(c, id, st, func(tt uint8, p []byte) error {
		touchActive()
		return tr.send(tt, id, p)
	}, cleanup)
	go dcToConn(c, st, func() {
		_ = tr.send(frameRst, id, nil)
	}, cleanup)
}

func (s *tunnelSess) teardown() {
	s.cancelFn()
	s.hy2Mu.Lock()
	if s.hy2Client != nil {
		_ = s.hy2Client.Close()
		s.hy2Client = nil
	}
	s.hy2Mu.Unlock()
	s.quicMu.Lock()
	if s.quicConn != nil {
		_ = s.quicConn.CloseWithError(0, "teardown")
		s.quicConn = nil
	}
	s.quicMu.Unlock()
	globalStats.activePeers.Store(0)
	if sc := s.getSc(); sc != nil {
		sc.sendLeave(s.peer, s.connID)
		sc.shutdown()
	}
	s.trMu.Lock()
	tr := s.tr
	s.trMu.Unlock()
	if tr != nil {
		tr.close()
	}
	s.reg.closeAll()
	if s.pc != nil {
		_ = s.pc.Close()
	}
}

func handleFrameConnect(reg *streamReg, tr *transport, typ uint8, id uint32, payload []byte) {
	switch typ {
	case frameData:
		st := reg.get(id)
		if st == nil {
			return
		}
		if !st.enqueue(payload) {
			_ = tr.send(frameRst, id, nil)
			reg.remove(id)
		}
	case frameFin:
		if st := reg.get(id); st != nil {
			st.halfClose()
		}
	case frameRst:
		if st := reg.remove(id); st != nil {
			st.stop()
		}
	}
}

func boolPtr(b bool) *bool { return &b }
