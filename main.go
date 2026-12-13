package main

import (
	"bytes"
	"image"
	"image/png"
	"log"
	"os"

	_ "embed"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"
)

// iconPNG is the application's picture; viva build also embeds it into the
// exe's resources, and the config hands it to the running window's taskbar.
//
//go:embed icon.png
var iconPNG []byte

func config(m *model) app.Config {
	cfg := app.Config{
		Title:          "ApiTool — API 调试工具",
		Width:          1120,
		Height:         740,
		MinWidth:       760,
		MinHeight:      500,
		WindowMode:     app.WindowCustomTitlebar,
		TitlebarHeight: 30,
		OnFileDrop:     m.onFileDrop,
	}
	if img, err := png.Decode(bytes.NewReader(iconPNG)); err == nil {
		if n, ok := img.(*image.NRGBA); ok && n.Bounds().Dx() == n.Bounds().Dy() {
			cfg.Icon = app.WindowIcon{Size: n.Bounds().Dx(), RGBA: n.Pix}
		}
	}
	return cfg
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-uninstall" {
		runUninstall()
		return
	}
	m := newModel()
	page := ui.NewPage(ui.PageConfig{View: m.page, Theme: &m.theme})
	cfg := page.Config(config(m))
	m.inv = cfg.Invalidator
	// 跟随系统: a system light/dark switch rebuilds the theme on this thread
	stopWatch := app.WatchSystemAppearance(func() {
		if m.followSystem {
			m.theme = m.buildTheme()
			if m.inv != nil {
				m.inv.Invalidate()
			}
		}
	})
	defer stopWatch()
	cleanupOldUpdate()
	var canvas gfx.Canvas
	err := app.RunCanvas(cfg, &canvas)
	// closing the window is the last chance to checkpoint the open tabs — a
	// user who never presses save still finds their workspace next launch
	m.persist()
	if err != nil {
		log.Fatal(err)
	}
}

func (m *model) invalidate() {
	if m.inv != nil {
		m.inv.Invalidate()
	}
}

// page declares the window. It runs again on every repaint, from the model.
func (m *model) page(c ui.C) {
	m.c = c
	theme := c.Theme()
	m.publishMockRules()
	m.drainMockHits()
	m.drainConnEvents()
	// Every tab's send effect is declared each paint, whether or not its tab
	// is on screen: stopping would cancel the request in flight. A result is
	// applied to the tab that sent it, so it waits there for its reader.
	for i := range m.tabs {
		t := m.tabs[i]
		if t.sendKey != nil {
			ui.Effect(c, t.eff, t.sendKey)
			if r, err, ok := t.eff.Take(); ok {
				m.applyResult(i, r, err)
			}
		}
	}
	if m.runKey != nil {
		ui.Effect(c, m.runEff, m.runKey)
		if r, err, ok := m.runEff.Take(); ok {
			m.advanceRun(r, err)
		}
	}
	// The OAuth2 authorization-code flow: the browser and loopback listener
	// live in an effect, so the window keeps painting while it waits.
	if m.oauthFlowKey != nil {
		ui.Effect(c, m.oauthFlow, *m.oauthFlowKey)
		if res, err, ok := m.oauthFlow.Take(); ok {
			m.oauthFlowKey = nil
			m.oauthBusy = false
			if err != nil {
				m.toaster.Show("OAuth2 授权失败", err.Error(), ui.ToastError)
			} else {
				msg := "Access Token 已缓存，后续请求会自动使用"
				if !res.ExpiresAt.IsZero() {
					msg = "有效期至 " + res.ExpiresAt.Format("15:04:05") + "，过期后自动刷新"
				}
				m.toaster.Show("OAuth2 授权成功", msg, ui.ToastSuccess)
			}
			m.invalidate()
		}
	}
	// The update check: seq 0 is the startup check, every 检查更新 click bumps
	// the key. A startup check stays quiet unless there IS an update; a manual
	// one always reports.
	ui.Effect(c, m.updateEff, m.updateSeq)
	if info, err, ok := m.updateEff.Take(); ok {
		if err != nil {
			info.err = err.Error()
		}
		m.updateInfo = info
		if info.available {
			m.toaster.ShowAction("发现新版本 "+info.version, "点击查看详情", ui.ToastInfo, "查看详情")
		} else if m.updateSeq > 0 {
			if info.err != "" {
				m.toaster.Show("检查更新失败", info.err, ui.ToastError)
			} else {
				m.toaster.Show("已是最新版本", "当前 v"+appVersion, ui.ToastSuccess)
			}
		}
	}
	if _, acted := m.toaster.Acted(); acted {
		m.updateOpen = true
	}
	if m.dlKey != "" {
		ui.Effect(c, m.dlEff, m.dlKey)
		if b, err, ok := m.dlEff.Take(); ok {
			m.dlKey = ""
			if err != nil {
				m.toaster.Show("下载失败", err.Error(), ui.ToastError)
			} else if err := applyUpdate(b); err != nil {
				m.toaster.Show("更新失败", err.Error(), ui.ToastError)
			} else {
				m.updateReady = true
			}
		}
	}
	// The app's shortcuts: send, save, new tab, close tab, from anywhere.
	if ui.Shortcut(c, ui.Primary, "enter") {
		m.send()
	}
	if ui.Shortcut(c, ui.Primary, "s") {
		m.openSave()
	}
	if ui.Shortcut(c, ui.Primary, "t") {
		m.newRequest()
	}
	if ui.Shortcut(c, ui.Primary, "w") {
		c.After(func() { m.requestCloseTab(m.tabIdx) })
	}
	if ui.Shortcut(c, ui.Primary, "tab") {
		c.After(func() { m.cycleTab(1) })
	}
	if ui.Shortcut(c, ui.Primary|gfx.ModifierShift, "tab") {
		c.After(func() { m.cycleTab(-1) })
	}
	if ui.Shortcut(c, ui.Primary, "n") {
		m.newRequest()
	}
	ui.Column(c).Fill().Children(func() {
		leading, trailing := app.TitlebarInsets()
		ui.Row(c).Height(30).PadLeft(leading).PadRight(trailing).Items(ui.Center).MovesWindow().Children(func() {
			ui.Spacer(c).Grow(1)
			ui.Text(c, "ApiTool — API 调试工具").Muted().FontSize(12)
			ui.Row(c).Grow(1).Justify(ui.End).Items(ui.Center).Children(func() {
				// The project's home and the update check sit before the theme
				// menu: titlebar controls take their own clicks despite
				// MovesWindow.
				if ui.Button(c, "GitHub").XSmall().Ghost().Icon(icoGithub).IconOnly().Tooltip(repoURL + " — 打开项目主页").Clicked() {
					c.After(func() { _ = app.OpenURL(repoURL) })
				}
				settingsBtn := ui.Button(c, "设置").XSmall().Ghost()
				if settingsBtn.Clicked() {
					m.settingsMenuOpen = true
				}
				ui.Menu(c, settingsBtn, &m.settingsMenuOpen, func(menu *ui.MenuItems) {
					if menu.Item("更改数据目录…").Clicked() {
						c.After(func() { m.openDataDirDialog() })
					}
					if menu.Item("请求设置…").Clicked() {
						c.After(func() { m.reqSettingsOpen = true })
					}
					if menu.Item("连接设置…").Clicked() {
						c.After(func() { m.openConnSettings() })
					}
					if menu.Item("历史设置…").Clicked() {
						c.After(func() { m.openHistorySettings() })
					}
					if menu.Item("运行设置…").Clicked() {
						c.After(func() { m.openRunSettings() })
					}
					if menu.Item("Cookie 管理…").Clicked() {
						c.After(func() { m.cookiesOpen = true })
					}
					menu.Separator()
					if menu.Item("检查更新").Clicked() {
						c.After(func() { m.updateSeq++ })
					}
					if menu.Item("关于 " + appName).Clicked() {
						c.After(func() { m.aboutOpen = true })
					}
				})
				themeLabel := themePresets[m.themeIdx].name
				if m.followSystem {
					themeLabel = "跟随系统"
				}
				themeBtn := ui.Button(c, themeLabel).XSmall().Ghost().Tooltip("切换主题")
				if themeBtn.Clicked() {
					m.themeMenuOpen = true
				}
				ui.Menu(c, themeBtn, &m.themeMenuOpen, func(menu *ui.MenuItems) {
					if menu.Item("跟随系统").Checked(m.followSystem).Clicked() {
						m.c.After(func() { m.setFollowSystem(true) })
					}
					menu.Separator()
					for i, p := range themePresets {
						i := i
						if menu.Item(p.name).Checked(!m.followSystem && i == m.themeIdx).Clicked() {
							m.c.After(func() { m.setTheme(i) })
						}
					}
				})
			})
		})
		ui.Row(c).Fill().Children(func() {
			// Splitter panes take no Fill: Width/Height carry the state's Pos,
			// and a Fill would take the room and ignore them.
			ui.Column(c).Width(m.splitSide.Pos).Background(theme.Card).Border(1, theme.Border).Children(func() {
				m.sidebarArea(c, theme)
			})
			ui.Splitter(c, &m.splitSide).Mins(180, 360)
			ui.Column(c).Grow(1).Children(func() {
				m.requestPanel(c, theme)
				ui.Splitter(c, &m.split).Mins(180, 180)
				m.responsePanel(c, theme)
			})
		})
	})
	ui.Toasts(c, &m.toaster)
	m.saveDialog(c)
	m.groupDialog(c)
	m.groupAuthDialog(c)
	m.envDialog(c)
	m.confirmDialog(c)
	m.importDialog(c)
	m.updateModal(c)
	m.dataDirDialog(c)
	m.varDialog(c)
	m.aboutDialog(c)
	m.deleteCollDialog(c)
	m.closeTabDialog(c)
	m.reqSettingsDialog(c)
	m.connSettingsDialog(c)
	m.connHeadersDialog(c)
	m.historySettingsDialog(c)
	m.cookiesDialog(c)
	m.dataRunDialog(c)
	m.runSettingsDialog(c)
	m.mockDialog(c)
	m.batchCloseDialog(c)
}
