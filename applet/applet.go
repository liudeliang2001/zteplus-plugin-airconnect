package applet

import (
	"bufio"
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web/*
var webFS embed.FS

const (
	pluginVersion  = "1.0.2"
	upstreamVer    = "1.12.8"
	maxLogLines    = 200
	summarySyncSec = 10
)

type engineState struct {
	Available bool   `json:"available"`
	Enabled   bool   `json:"enabled"`
	Running   bool   `json:"running"`
	PID       int    `json:"pid,omitempty"`
	LastError string `json:"last_error,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
}

type managedProc struct {
	name    string
	binPath string
	xmlPath string
	mu      sync.Mutex
	cmd     *exec.Cmd
	cancel  context.CancelFunc
	state   engineState
}

type supervisor struct {
	pkgDir     string
	cfgDir     string
	dataDir    string
	runtimeDir string
	lanIP      string
	hostAPI    string
	hostToken  string

	mu       sync.Mutex
	cfg      Config
	upnp     *managedProc
	cast     *managedProc
	logs     []string
	speakers []Speaker
	lastSum  string
	httpCli  *http.Client
}

func newSupervisor() *supervisor {
	pkgDir := envOr("RPKG_PKG_DIR", ".")
	cfgDir := envOr("RPKG_CONFIG_DIR", filepath.Join(pkgDir, "config"))
	dataDir := envOr("RPKG_DATA_DIR", filepath.Join(pkgDir, "data"))
	rtDir := envOr("RPKG_RUNTIME_DIR", "/tmp/airconnect")
	lanIP := strings.TrimSpace(os.Getenv("RPKG_LAN_IP"))
	if lanIP == "" {
		lanIP = detectFallbackLANIP()
	}
	_ = os.MkdirAll(cfgDir, 0o755)
	_ = os.MkdirAll(dataDir, 0o755)
	_ = os.MkdirAll(filepath.Join(rtDir, "bin"), 0o755)

	s := &supervisor{
		pkgDir:     pkgDir,
		cfgDir:     cfgDir,
		dataDir:    dataDir,
		runtimeDir: rtDir,
		lanIP:      lanIP,
		hostAPI:    strings.TrimRight(strings.TrimSpace(os.Getenv("RPKG_HOST_API")), "/"),
		hostToken:  strings.TrimSpace(os.Getenv("RPKG_HOST_TOKEN")),
		cfg:        loadConfig(filepath.Join(cfgDir, "main.json")),
		upnp: &managedProc{
			name:    "airupnp",
			xmlPath: filepath.Join(dataDir, "airupnp.xml"),
		},
		cast: &managedProc{
			name:    "aircast",
			xmlPath: filepath.Join(dataDir, "aircast.xml"),
		},
		httpCli: &http.Client{
			Timeout:   6 * time.Second,
			Transport: &http.Transport{Proxy: nil},
		},
	}
	s.prepareBinaries()
	s.refreshSpeakers()
	return s
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func detectFallbackLANIP() string {
	for _, name := range []string{"br0", "br-lan", "en0", "eth0"} {
		ifi, err := net.InterfaceByName(name)
		if err != nil || ifi.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := ifi.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok {
				if v4 := ipn.IP.To4(); v4 != nil && !v4.IsLoopback() {
					return v4.String()
				}
			}
		}
	}
	return "127.0.0.1"
}

func (s *supervisor) logf(format string, args ...any) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	log.Println(line)
	s.mu.Lock()
	s.logs = append(s.logs, line)
	if len(s.logs) > maxLogLines {
		s.logs = s.logs[len(s.logs)-maxLogLines:]
	}
	s.mu.Unlock()
}

func unpackXZ(src, dst string) error {
	if fi, err := os.Stat(dst); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		return nil
	}
	tmp := dst + ".tmp." + strconv.Itoa(os.Getpid())
	var cmd *exec.Cmd
	switch {
	case isExecutable("/lxc/lxclower/bin/busybox"):
		cmd = exec.Command("/lxc/lxclower/bin/busybox", "xzcat", src)
	case lookPathOK("xzcat"):
		cmd = exec.Command("xzcat", src)
	case lookPathOK("unxz"):
		cmd = exec.Command("unxz", "-c", src)
	default:
		return fmt.Errorf("未找到 xzcat/unxz 工具，无法解压 %s", filepath.Base(src))
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	cmd.Stdout = f
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	err = cmd.Run()
	closeErr := f.Close()
	if err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("解压 %s 失败: %v (%s)", filepath.Base(src), err, strings.TrimSpace(errBuf.String()))
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	return os.Rename(tmp, dst)
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0
}

func lookPathOK(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (s *supervisor) probeOneBinary(mp *managedProc) {
	rawPath := filepath.Join(s.pkgDir, "bin", mp.name)
	xzPath := filepath.Join(s.pkgDir, "bin", mp.name+".xz")
	if isExecutable(rawPath) {
		mp.binPath = rawPath
		mp.state.Available = true
		return
	}
	if _, err := os.Stat(xzPath); err == nil {
		mp.state.Available = true
	}
}

func (s *supervisor) ensureBinaryReady(mp *managedProc) (string, error) {
	rawPath := filepath.Join(s.pkgDir, "bin", mp.name)
	if isExecutable(rawPath) {
		return rawPath, nil
	}
	xzPath := filepath.Join(s.pkgDir, "bin", mp.name+".xz")
	rtPath := filepath.Join(s.runtimeDir, "bin", mp.name)
	if err := unpackXZ(xzPath, rtPath); err != nil {
		return "", err
	}
	return rtPath, nil
}

func (s *supervisor) prepareBinaries() {
	s.probeOneBinary(s.upnp)
	s.probeOneBinary(s.cast)
}

func (s *supervisor) effectiveBindIP(cfg Config) string {
	if strings.TrimSpace(cfg.BindAddr) != "" {
		return strings.TrimSpace(cfg.BindAddr)
	}
	return s.lanIP
}

func (s *supervisor) buildArgs(mp *managedProc, cfg Config) []string {
	args := []string{"-Z", "-I", "-k", "-x", mp.xmlPath}
	if bind := s.effectiveBindIP(cfg); bind != "" {
		args = append(args, "-b", bind)
	}
	if cfg.Codec != "" {
		codec := cfg.Codec
		// aircast does not support raw pcm; fall back cleanly to flac.
		if mp.name == "aircast" && codec == "pcm" {
			codec = "flac"
		}
		args = append(args, "-c", codec)
	}
	if cfg.Latency != "" {
		args = append(args, "-l", cfg.Latency)
	}
	if cfg.NameFormat != "" {
		args = append(args, "-N", cfg.NameFormat)
	}
	if cfg.PortRange != "" {
		args = append(args, "-a", cfg.PortRange)
	}
	if cfg.Drift {
		args = append(args, "-r")
	}
	return args
}

func (s *supervisor) startEngine(parentCtx context.Context, mp *managedProc, cfg Config, want bool) {
	mp.mu.Lock()
	mp.state.Enabled = want
	if !mp.state.Available || !want {
		mp.mu.Unlock()
		// Reclaim tmpfs RAM when an optional engine (e.g. aircast) is disabled.
		_ = os.Remove(filepath.Join(s.runtimeDir, "bin", mp.name))
		return
	}
	if mp.cancel != nil {
		mp.cancel()
		mp.cancel = nil
	}
	mp.mu.Unlock()

	bin, err := s.ensureBinaryReady(mp)
	if err != nil {
		s.recordEngineErr(mp, err.Error())
		s.logf("%s 准备二进制失败: %v", mp.name, err)
		return
	}

	mp.mu.Lock()
	mp.binPath = bin
	ctx, cancel := context.WithCancel(parentCtx)
	mp.cancel = cancel
	args := s.buildArgs(mp, cfg)
	mp.mu.Unlock()

	go func() {
		backoff := 2 * time.Second
		for {
			if ctx.Err() != nil {
				return
			}
			cmd := exec.Command(bin, args...)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				s.recordEngineErr(mp, err.Error())
				return
			}
			stderr, err := cmd.StderrPipe()
			if err != nil {
				s.recordEngineErr(mp, err.Error())
				return
			}
			if err := cmd.Start(); err != nil {
				s.recordEngineErr(mp, err.Error())
				s.logf("%s 启动失败: %v", mp.name, err)
			} else {
				mp.mu.Lock()
				mp.cmd = cmd
				mp.state.Running = true
				mp.state.PID = cmd.Process.Pid
				mp.state.LastError = ""
				mp.state.StartedAt = time.Now().Format(time.RFC3339)
				mp.mu.Unlock()
				s.logf("%s 已启动 (PID %d, bind=%s, codec=%s)", mp.name, cmd.Process.Pid, s.effectiveBindIP(cfg), cfg.Codec)

				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); s.pipeLogs(mp.name, stdout) }()
				go func() { defer wg.Done(); s.pipeLogs(mp.name, stderr) }()

				stopDone := make(chan struct{})
				go func() {
					select {
					case <-ctx.Done():
						if cmd.Process != nil {
							_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
							select {
							case <-stopDone:
							case <-time.After(3 * time.Second):
								_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
							}
						}
					case <-stopDone:
					}
				}()

				waitErr := cmd.Wait()
				close(stopDone)
				wg.Wait()

				mp.mu.Lock()
				mp.cmd = nil
				mp.state.Running = false
				mp.state.PID = 0
				if ctx.Err() == nil && waitErr != nil {
					mp.state.LastError = waitErr.Error()
				}
				mp.mu.Unlock()

				if ctx.Err() != nil {
					s.logf("%s 已停止", mp.name)
					return
				}
				s.logf("%s 异常退出 (%v)，%s 后自动拉起", mp.name, waitErr, backoff)
			}

			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
				if backoff < 30*time.Second {
					backoff *= 2
				}
			}
		}
	}()
}

func (s *supervisor) stopEngine(mp *managedProc) {
	mp.mu.Lock()
	cancel := mp.cancel
	mp.cancel = nil
	cmd := mp.cmd
	mp.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if cmd != nil && cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			mp.mu.Lock()
			still := mp.state.Running
			mp.mu.Unlock()
			if !still {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
}

func (s *supervisor) recordEngineErr(mp *managedProc, msg string) {
	mp.mu.Lock()
	mp.state.Running = false
	mp.state.PID = 0
	mp.state.LastError = msg
	mp.mu.Unlock()
}

func (s *supervisor) pipeLogs(tag string, r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), 32*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		s.logf("[%s] %s", tag, line)
	}
}

func (s *supervisor) restartAll(parentCtx context.Context) {
	s.stopEngine(s.upnp)
	s.stopEngine(s.cast)
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	s.startEngine(parentCtx, s.upnp, cfg, cfg.EnableUPnP)
	s.startEngine(parentCtx, s.cast, cfg, cfg.EnableCast)
	s.pushHostSummary(false)
}

func (s *supervisor) refreshSpeakers() []Speaker {
	var all []Speaker
	if raw, err := os.ReadFile(s.upnp.xmlPath); err == nil {
		all = append(all, ParseAirConnectXML(raw, "upnp")...)
	}
	if raw, err := os.ReadFile(s.cast.xmlPath); err == nil {
		all = append(all, ParseAirConnectXML(raw, "cast")...)
	}
	s.mu.Lock()
	s.speakers = all
	s.mu.Unlock()
	return all
}

func (s *supervisor) pushHostSummary(onlyIfChanged bool) {
	if s.hostAPI == "" || s.hostToken == "" {
		return
	}
	speakers := s.refreshSpeakers()
	upnpCount, castCount, enabledCount := 0, 0, 0
	for _, sp := range speakers {
		if sp.Enabled {
			enabledCount++
		}
		if sp.Protocol == "upnp" {
			upnpCount++
		} else {
			castCount++
		}
	}
	s.upnp.mu.Lock()
	upnpRun := s.upnp.state.Running
	s.upnp.mu.Unlock()
	s.cast.mu.Lock()
	castRun := s.cast.state.Running
	s.cast.mu.Unlock()
	s.mu.Lock()
	codec := s.cfg.Codec
	s.mu.Unlock()

	var text string
	switch {
	case !upnpRun && !castRun:
		text = "桥接服务未启动"
	case enabledCount > 0:
		text = fmt.Sprintf("已桥接 %d 台 AirPlay 音箱（DLNA %d · Cast %d）", enabledCount, upnpCount, castCount)
	default:
		text = "等待发现局域网 DLNA / Chromecast 音箱"
	}

	payload := map[string]any{
		"summary": text,
		"metrics": map[string]string{
			"speakers": strconv.Itoa(enabledCount),
			"dlna":     strconv.Itoa(upnpCount),
			"cast":     strconv.Itoa(castCount),
			"codec":    codec,
		},
	}
	body, _ := json.Marshal(payload)
	key := string(body)
	s.mu.Lock()
	if onlyIfChanged && s.lastSum == key {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	req, err := http.NewRequest(http.MethodPost, s.hostAPI+"/v1/summary", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.hostToken)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return // do not record lastSum; retry next cycle
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return // host rejected; retry next cycle
	}
	s.mu.Lock()
	s.lastSum = key
	s.mu.Unlock()
}

func (s *supervisor) buildHandler(parentCtx context.Context) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "version": pluginVersion})
	})
	mux.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		speakers := s.refreshSpeakers()
		s.upnp.mu.Lock()
		uSt := s.upnp.state
		s.upnp.mu.Unlock()
		s.cast.mu.Lock()
		cSt := s.cast.state
		s.cast.mu.Unlock()
		s.mu.Lock()
		cfg := s.cfg
		logs := append([]string(nil), s.logs...)
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"version":          pluginVersion,
			"upstream_version": upstreamVer,
			"lan_ip":           s.lanIP,
			"effective_bind":   s.effectiveBindIP(cfg),
			"config":           cfg,
			"engines": map[string]engineState{
				"upnp": uSt,
				"cast": cSt,
			},
			"speakers": speakers,
			"logs":     logs,
		})
	})
	mux.HandleFunc("/api/config", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var next Config
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&next); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的 JSON 请求"})
			return
		}
		norm, err := next.Normalize()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err := saveConfig(filepath.Join(s.cfgDir, "main.json"), norm); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.mu.Lock()
		s.cfg = norm
		s.mu.Unlock()
		s.logf("配置已更新，正在平滑重启桥接引擎")
		s.restartAll(parentCtx)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": norm})
	})
	mux.HandleFunc("/api/device", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		var patch DevicePatch
		if err := json.NewDecoder(io.LimitReader(r.Body, 16*1024)).Decode(&patch); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "无效的 JSON 请求"})
			return
		}
		mp := s.upnp
		if patch.Protocol == "cast" {
			mp = s.cast
		}
		// Stop target engine briefly before editing its XML so -I auto-save never races.
		s.stopEngine(mp)
		raw, err := os.ReadFile(mp.xmlPath)
		if err != nil {
			s.restartAll(parentCtx)
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "尚未生成设备配置文件，请先扫描音箱"})
			return
		}
		updated, err := PatchAirConnectXML(raw, patch)
		if err != nil {
			s.restartAll(parentCtx)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		tmp := mp.xmlPath + ".tmp"
		if err := os.WriteFile(tmp, updated, 0o600); err != nil {
			s.restartAll(parentCtx)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if err := os.Rename(tmp, mp.xmlPath); err != nil {
			s.restartAll(parentCtx)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.logf("已更新音箱 %s (%s) 配置", patch.Name, patch.Protocol)
		s.mu.Lock()
		cfg := s.cfg
		s.mu.Unlock()
		want := cfg.EnableUPnP
		if mp == s.cast {
			want = cfg.EnableCast
		}
		s.startEngine(parentCtx, mp, cfg, want)
		speakers := s.refreshSpeakers()
		s.pushHostSummary(false)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "speakers": speakers})
	})
	mux.HandleFunc("/api/rescan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}
		s.logf("手动触发重新扫描局域网音箱")
		s.restartAll(parentCtx)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "已重新触发局域网音箱扫描，请等待 5–10 秒刷新"})
	})

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	})

	sub, err := fs.Sub(webFS, "web")
	if err == nil {
		fileSrv := http.FileServer(http.FS(sub))
		mux.Handle("/", fileSrv)
	}
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Main is the applet entry point (compatible with ZTEPlus applet convention).
func Main() {
	fsFlags := flag.NewFlagSet("airconnect", flag.ContinueOnError)
	listenFlag := fsFlags.String("listen", "", "HTTP listen address (default 127.0.0.1:$RPKG_ADMIN_PORT)")
	_ = fsFlags.Parse(os.Args[1:])

	s := newSupervisor()
	listen := strings.TrimSpace(*listenFlag)
	if listen == "" {
		port := strings.TrimSpace(os.Getenv("RPKG_ADMIN_PORT"))
		if port == "" {
			port = "9120"
		}
		listen = "127.0.0.1:" + port
		_ = os.WriteFile(filepath.Join(s.runtimeDir, "admin.port"), []byte(port+"\n"), 0o644)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	srv := &http.Server{
		Addr:              listen,
		Handler:           s.buildHandler(ctx),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		log.Fatalf("[airconnect] listen %s failed: %v", listen, err)
	}
	s.logf("AirConnect 控制面 v%s (上游 v%s) 已监听 %s", pluginVersion, upstreamVer, listen)

	// Start child bridges.
	s.restartAll(ctx)

	// Periodically refresh speaker discovery and report summary to ZTEPlus host.
	go func() {
		// Initial delayed report so airupnp finishes its first SSDP probe.
		select {
		case <-ctx.Done():
			return
		case <-time.After(6 * time.Second):
			s.pushHostSummary(false)
		}
		tk := time.NewTicker(summarySyncSec * time.Second)
		defer tk.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tk.C:
				s.pushHostSummary(true)
			}
		}
	}()

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("[airconnect] http error: %v", err)
		}
	}()

	<-ctx.Done()
	s.logf("收到退出信号，正在停止桥接引擎…")
	s.stopEngine(s.upnp)
	s.stopEngine(s.cast)
	shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	s.logf("AirConnect 已干净退出")
}
