package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"auto-login-network-win/internal/autostart"
	"auto-login-network-win/internal/config"
	"auto-login-network-win/internal/daemon"
	"auto-login-network-win/internal/logger"
	"auto-login-network-win/internal/network"
	"auto-login-network-win/internal/winui"
)

func main() {
	winui.EnableDPIAware()

	mutexHandle, acquired := winui.AcquireSingleInstanceMutex("Local\\AutoLoginNetworkDaemonMutex")
	if !acquired {
		winui.ShowInfo(0, "AutoLogin", "校园网自动守护已经在运行中，请查看右下角系统托盘图标。")
		return
	}
	defer winui.ReleaseHandle(mutexHandle)

	appDir, err := config.AppDir()
	if err != nil {
		winui.ShowError(0, "启动失败", fmt.Sprintf("无法创建配置目录: %v", err))
		return
	}

	logPath := filepath.Join(appDir, "autologin.log")
	log, err := logger.New(logPath)
	if err != nil {
		winui.ShowError(0, "启动失败", fmt.Sprintf("无法打开日志文件: %v", err))
		return
	}
	defer log.Close()

	log.Infof("==== AutoLoginNetwork 启动 ====")

	cfg, cfgPath, err := config.Load()
	if err != nil {
		log.Warnf("读取配置失败，已回退默认配置 (%s): %v", cfgPath, err)
	}
	cfg.Normalize()

	if cfg.AutoStart && !autostart.IsEnabled() {
		if err := autostart.SetEnabled(true); err != nil {
			log.Warnf("同步开机自启失败: %v", err)
		}
	} else if !cfg.AutoStart && autostart.IsEnabled() {
		cfg.AutoStart = true
		_ = config.Save(cfg)
	}

	var cfgMu sync.Mutex
	getCfg := func() config.Config {
		cfgMu.Lock()
		defer cfgMu.Unlock()
		return cfg
	}
	setCfg := func(next config.Config) {
		cfgMu.Lock()
		cfg = next
		cfgMu.Unlock()
	}

	client := network.NewClient()
	var tray *winui.TrayApp

	d := daemon.New(cfg, client, log, func(snap daemon.StatusSnapshot) {
		if tray != nil {
			tray.UpdateStatus(snap)
		}
	})

	runDiagnose := func(parentHWND uintptr) {
		cur := getCfg()
		outPath := filepath.Join(appDir, "portal-diagnostics.txt")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := network.ExportDiagnostics(ctx, cur.ProbeURL, cur.PortalURL, outPath); err != nil {
				log.Errorf("导出诊断失败: %v", err)
				winui.ShowError(parentHWND, "导出诊断失败", err.Error())
				return
			}
			log.Infof("已导出认证页诊断至: %s", outPath)
			_ = winui.OpenWithShell(outPath)
		}()
	}

	dlg := winui.NewSettingsDialog(
		func(next config.Config) error {
			if err := config.Save(next); err != nil {
				return err
			}
			if err := autostart.SetEnabled(next.AutoStart); err != nil {
				log.Warnf("设置开机自启失败: %v", err)
				return fmt.Errorf("配置已保存，但设置开机自启失败: %w", err)
			}
			setCfg(next)
			d.UpdateConfig(next)
			log.Infof("已保存账号配置 (user=%s, isp=%s, interval=%ds, auto_start=%v)",
				next.Username, next.ISP, next.CheckIntervalSec, next.AutoStart)
			return nil
		},
		runDiagnose,
	)

	tray = winui.NewTrayApp(winui.TrayCallbacks{
		OnOpenSettings: func() {
			dlg.Show(getCfg())
		},
		OnCheckNow: func() {
			log.Infof("用户手动触发立即检测")
			d.TriggerNow()
		},
		OnTogglePause: func() {
			snap := d.Snapshot()
			d.SetPaused(!snap.Paused)
		},
		OnToggleAuto: func() {
			cur := getCfg()
			nextVal := !autostart.IsEnabled()
			if err := autostart.SetEnabled(nextVal); err != nil {
				log.Errorf("切换开机自启失败: %v", err)
				winui.ShowError(0, "设置失败", fmt.Sprintf("无法更新开机自启: %v", err))
				return
			}
			cur.AutoStart = nextVal
			setCfg(cur)
			if err := config.Save(cur); err != nil {
				log.Warnf("保存开机自启状态失败: %v", err)
			}
			log.Infof("开机自启已更新: %v", nextVal)
		},
		IsAutoStart: func() bool {
			return autostart.IsEnabled()
		},
		OnDiagnose: func() {
			runDiagnose(0)
		},
		OnOpenLog: func() {
			if err := winui.OpenWithShell(log.Path()); err != nil {
				log.Errorf("打开日志失败: %v", err)
				winui.ShowError(0, "打开日志失败", err.Error())
			}
		},
		OnQuit: func() {
			log.Infof("收到退出指令，正在停止守护...")
			d.Stop()
		},
	})

	d.Start()
	tray.UpdateStatus(d.Snapshot())

	if !config.IsConfigured(cfg) {
		dlg.Show(cfg)
	}

	if err := tray.Run(); err != nil {
		log.Errorf("托盘消息循环异常退出: %v", err)
	}
	d.Stop()
	log.Infof("==== AutoLoginNetwork 已退出 ====")
}
