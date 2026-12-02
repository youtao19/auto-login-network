package daemon

import (
	"context"
	"fmt"
	"sync"
	"time"

	"auto-login-network-win/internal/config"
	"auto-login-network-win/internal/logger"
	"auto-login-network-win/internal/network"
)

// State represents the daemon's current operational state.
type State int

const (
	StateStarting State = iota
	StateOnline
	StateReconnecting
	StateNotCampus
	StatePaused
	StateUnconfigured
	StateError
)

// StatusSnapshot is an immutable snapshot of daemon status for UI display.
type StatusSnapshot struct {
	State               State
	Message             string
	ReconnectCount      int
	ConsecutiveFailures int
	Paused              bool
	LastCheckTime       time.Time
	LastReconnectTime   time.Time
}

// Daemon periodically probes network connectivity and triggers Dr.COM login when needed.
type Daemon struct {
	mu       sync.Mutex
	cfg      config.Config
	client   *network.Client
	log      *logger.Logger
	snap     StatusSnapshot
	onChange func(StatusSnapshot)
	// The revision lets an explicit retry or settings save supersede an
	// authentication attempt that was already running.
	authRevision uint64
	authRejected bool

	wakeCh chan struct{}
	stopCh chan struct{}
	doneCh chan struct{}
}

// New creates a new background daemon.
func New(cfg config.Config, client *network.Client, log *logger.Logger, onChange func(StatusSnapshot)) *Daemon {
	initialState := StateStarting
	initialMsg := "正在检测网络..."
	if !config.IsConfigured(cfg) {
		initialState = StateUnconfigured
		initialMsg = "请先配置校园网账号密码"
	}
	return &Daemon{
		cfg:      cfg,
		client:   client,
		log:      log,
		onChange: onChange,
		snap: StatusSnapshot{
			State:   initialState,
			Message: initialMsg,
		},
		wakeCh: make(chan struct{}, 1),
		stopCh: make(chan struct{}),
		doneCh: make(chan struct{}),
	}
}

// Start launches the daemon loop in a background goroutine.
func (d *Daemon) Start() {
	go d.loop()
}

// Stop signals the daemon to exit and waits for the loop to terminate.
func (d *Daemon) Stop() {
	select {
	case <-d.stopCh:
	default:
		close(d.stopCh)
	}
	<-d.doneCh
}

// TriggerNow wakes the daemon immediately to run a connectivity check.
func (d *Daemon) TriggerNow() {
	d.mu.Lock()
	d.snap.ConsecutiveFailures = 0
	d.authRevision++
	d.authRejected = false
	d.mu.Unlock()
	d.wake()
}

// SetPaused pauses or resumes automatic connectivity checks.
func (d *Daemon) SetPaused(paused bool) {
	d.mu.Lock()
	d.snap.Paused = paused
	if paused {
		d.snap.State = StatePaused
		d.snap.Message = "已暂停自动重连"
	} else {
		d.snap.ConsecutiveFailures = 0
		d.snap.State = StateStarting
		d.snap.Message = "正在恢复检测..."
	}
	snap := d.snap
	d.mu.Unlock()

	d.log.Infof("自动重连状态切换: paused=%v", paused)
	d.notify(snap)
	if !paused {
		d.wake()
	}
}

// UpdateConfig replaces the active configuration and wakes the daemon.
func (d *Daemon) UpdateConfig(cfg config.Config) {
	cfg.Normalize()
	d.mu.Lock()
	d.cfg = cfg
	d.snap.ConsecutiveFailures = 0
	d.authRevision++
	d.authRejected = false
	if !config.IsConfigured(cfg) && !d.snap.Paused {
		d.snap.State = StateUnconfigured
		d.snap.Message = "请先配置校园网账号密码"
	}
	snap := d.snap
	d.mu.Unlock()

	d.notify(snap)
	d.wake()
}

// Snapshot returns the current status snapshot.
func (d *Daemon) Snapshot() StatusSnapshot {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.snap
}

func (d *Daemon) wake() {
	select {
	case d.wakeCh <- struct{}{}:
	default:
	}
}

func (d *Daemon) loop() {
	defer close(d.doneCh)

	// Run first check immediately on startup; if router is already online,
	// CheckConnectivity returns ProbeOnline and skips login cleanly.
	d.checkOnce()

	for {
		wait := d.nextInterval()
		timer := time.NewTimer(wait)
		select {
		case <-d.stopCh:
			timer.Stop()
			return
		case <-d.wakeCh:
			timer.Stop()
			d.checkOnce()
		case <-timer.C:
			d.checkOnce()
		}
	}
}

func (d *Daemon) nextInterval() time.Duration {
	d.mu.Lock()
	cfg := d.cfg
	paused := d.snap.Paused
	failures := d.snap.ConsecutiveFailures
	d.mu.Unlock()

	if paused || !config.IsConfigured(cfg) {
		return 15 * time.Second
	}

	base := time.Duration(cfg.CheckIntervalSec) * time.Second
	if base < 2*time.Second {
		base = 2 * time.Second
	}

	switch {
	case failures >= 6:
		if base < 60*time.Second {
			return 60 * time.Second
		}
	case failures >= 3:
		if base < 30*time.Second {
			return 30 * time.Second
		}
	}
	return base
}

func (d *Daemon) checkOnce() {
	d.mu.Lock()
	cfg := d.cfg
	paused := d.snap.Paused
	prevState := d.snap.State
	authRevision := d.authRevision
	authRejected := d.authRejected
	d.mu.Unlock()

	if paused {
		return
	}
	if !config.IsConfigured(cfg) {
		d.setStatus(StateUnconfigured, "请先配置校园网账号密码", false, false)
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	// Step 1: Fast probe first. Avoid touching the portal when already online.
	probe := network.CheckConnectivity(ctx, cfg.ProbeURL, cfg.PortalURL)
	switch probe.Result {
	case network.ProbeOnline:
		if prevState != StateOnline {
			d.log.Infof("网络在线 (%s)", probe.Detail)
		}
		d.rememberTerminalMAC(probe.Vars.ClientMAC)
		d.setStatus(StateOnline, "网络正常", false, true)
		return

	case network.ProbeNotCampus:
		if prevState != StateNotCampus {
			d.log.Warnf("未连接到校园网环境: %s", probe.Detail)
		}
		d.setStatus(StateNotCampus, probe.Detail, false, false)
		return

	case network.ProbePortalAlreadyLoggedIn:
		if prevState != StateError {
			d.log.Warnf("网关状态异常: %s", probe.Detail)
		}
		d.setStatus(StateError, probe.Detail, false, false)
		return

	case network.ProbeNeedsLogin:
		if authRejected {
			d.setStatus(StateError, "校园网拒绝了登录，请核对设置后保存或手动重试", false, false)
			return
		}
		d.log.Warnf("检测到掉线，开始自动重登 (%s)", probe.Detail)
		d.setStatus(StateReconnecting, "检测到掉线，正在重连...", false, false)

		strategy, err := d.client.Login(ctx, cfg, probe.PortalHTML, probe.Vars)
		if err != nil {
			if network.IsAuthFailure(err) {
				d.mu.Lock()
				if d.authRevision == authRevision {
					d.authRejected = true
				}
				d.mu.Unlock()
			}
			d.log.Errorf("自动重登失败: %v", err)
			d.setStatus(StateError, fmt.Sprintf("重登失败: %v", err), true, false)
			return
		}

		d.log.Infof("自动重登成功，使用方式: %s", strategy)
		d.setOnlineAfterReconnect()
	}
}

// rememberTerminalMAC caches the MAC the gateway registered for this network so a
// later login can send it. Behind a NAT it is the router's MAC, not a local NIC.
func (d *Daemon) rememberTerminalMAC(mac string) {
	if mac == "" {
		return
	}
	d.mu.Lock()
	if d.cfg.TerminalMAC == mac {
		d.mu.Unlock()
		return
	}
	d.cfg.TerminalMAC = mac
	cfg := d.cfg
	d.mu.Unlock()

	if err := config.Save(cfg); err != nil {
		d.log.Warnf("保存网关终端 MAC 失败: %v", err)
		return
	}
	d.log.Infof("已记录网关终端 MAC: %s", mac)
}

func (d *Daemon) setStatus(state State, message string, incFailure, resetFailure bool) {
	d.mu.Lock()
	d.snap.State = state
	d.snap.Message = message
	d.snap.LastCheckTime = time.Now()
	if incFailure {
		d.snap.ConsecutiveFailures++
	}
	if resetFailure {
		d.snap.ConsecutiveFailures = 0
	}
	snap := d.snap
	d.mu.Unlock()

	d.notify(snap)
}

func (d *Daemon) setOnlineAfterReconnect() {
	now := time.Now()
	d.mu.Lock()
	d.snap.State = StateOnline
	d.snap.Message = "自动重连成功"
	d.snap.ReconnectCount++
	d.snap.ConsecutiveFailures = 0
	d.snap.LastCheckTime = now
	d.snap.LastReconnectTime = now
	snap := d.snap
	d.mu.Unlock()

	d.notify(snap)
}

func (d *Daemon) notify(snap StatusSnapshot) {
	if d.onChange != nil {
		d.onChange(snap)
	}
}
