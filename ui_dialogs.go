package main

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/ui"
)

// mockDialog edits one rule's status and body; the method and path edit
// inline in the sidebar row.
func (m *model) mockDialog(c ui.C) {
	ui.Modal(c, &m.mockOpen, "编辑 Mock 响应", func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "方法与路径").Muted()
				rule := m.mockEditRule()
				if rule != nil {
					ui.Text(c, rule.Method+" "+rule.Path).Mono().FontSize(12).Grow(1).Ellipsis()
				}
			})
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "状态码").Muted()
				ui.TextField(c, &m.mockStatusDraft, "状态码", "200").Width(90)
				ui.Text(c, "留空为 200").Muted().FontSize(12)
				ui.Spacer(c)
			})
			ui.Text(c, "响应体").Muted()
			ui.TextArea(c, &m.mockDraft, "响应体", "{\n  \"ok\": true\n}").Height(180).Grow(1).Mono()
			if s := strings.TrimSpace(m.mockDraft); s != "" && !json.Valid([]byte(s)) {
				ui.Text(c, "不是合法 JSON，将按 text/plain 返回").Muted().FontSize(12)
			}
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.mockOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				m.applyMockDialog()
			}
		})
	})
}

// dataRunDialog confirms the CSV the user picked: what the columns are and how
// many passes the collection will run.
func (m *model) dataRunDialog(c ui.C) {
	ui.Modal(c, &m.dataRunOpen, "数据驱动运行", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, m.dataRunFile).Mono().FontSize(13)
			ui.Text(c, fmt.Sprintf("共 %d 行数据 × %d 个请求 × %d 轮迭代 = %d 次请求。",
				len(m.dataRunRows), len(m.dataRunIndices), m.runIterationCount(),
				len(m.dataRunIndices)*len(m.dataRunRows)*m.runIterationCount())).FontSize(13)
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, "列").Muted().FontSize(12)
				ui.Text(c, strings.Join(m.dataRunCols, " · ")).FontSize(12).Grow(1).Ellipsis()
			})
			ui.Text(c, "每行数据以 {{列名}} 参与该轮所有请求、请求体与断言，优先于环境变量。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "换文件…").Outline().Tooltip("重新选择一个 CSV").Clicked() {
				c.After(func() { m.pickDataRunFile() })
			}
			if ui.Button(c, "取消").Outline().Clicked() {
				m.dataRunOpen = false
			}
			if ui.Button(c, "运行").Clicked() {
				m.dataRunOpen = false
				m.startDataRun(m.dataRunIndices, m.dataRunFile, m.dataRunCols, m.dataRunRows)
			}
		})
	})
}

// openRunSettings fills the runner dialog's drafts from the live values.
func (m *model) openRunSettings() {
	m.runIterText = strconv.Itoa(m.runIterationCount())
	m.runDelayText = strconv.Itoa(m.runDelayMs)
	m.runRetryText = strconv.Itoa(m.runRetries)
	m.runSettingsOpen = true
}

// runSettingsDialog edits the collection runner's global behaviour: how many
// passes, the pause between requests, retry count and stop-on-failure. It
// applies to both plain and data-driven runs.
func (m *model) runSettingsDialog(c ui.C) {
	ui.Modal(c, &m.runSettingsOpen, "运行设置", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "迭代次数").Muted()
				ui.TextField(c, &m.runIterText, "迭代次数", "1").Width(100)
				ui.Text(c, "1～100，每轮依次跑完所选请求").Muted().FontSize(12)
			})
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "请求间隔").Muted()
				ui.TextField(c, &m.runDelayText, "间隔毫秒", "0").Width(100)
				ui.Text(c, "毫秒，0 表示不等待；重试前也会等待").Muted().FontSize(12)
			})
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "失败重试").Muted()
				ui.TextField(c, &m.runRetryText, "重试次数", "0").Width(100)
				ui.Text(c, "0～10 次，仅记录最后一次结果").Muted().FontSize(12)
			})
			ui.Checkbox(c, &m.runStopOnFail, "失败即停")
			ui.Text(c, "“失败”指网络错误、5xx 响应或断言未通过；4xx 交给断言判断。开了失败即停也会先把重试用尽。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.runSettingsOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				iters, ok := parseSettingInt(m.runIterText, 0, 100)
				if !ok {
					m.toaster.Show("运行设置无效", "迭代次数应为 1～100", ui.ToastError)
					return
				}
				delay, ok := parseSettingInt(m.runDelayText, 0, 60000)
				if !ok {
					m.toaster.Show("运行设置无效", "请求间隔应为 0～60000 毫秒", ui.ToastError)
					return
				}
				retries, ok := parseSettingInt(m.runRetryText, 0, 10)
				if !ok {
					m.toaster.Show("运行设置无效", "失败重试应为 0～10 次", ui.ToastError)
					return
				}
				if iters == 0 {
					iters = 1
				}
				m.runIterations = iters
				m.runDelayMs = delay
				m.runRetries = retries
				m.runSettingsOpen = false
				m.persist()
				m.toaster.Show("运行设置已保存", fmt.Sprintf("迭代 %d 轮 · 间隔 %d ms · 重试 %d 次", iters, delay, retries), ui.ToastSuccess)
			}
		})
	})
}

// reqSettingsDialog edits the request-wide settings: the timeout every send
// uses (the store keeps the live value; the field is the editing copy).
func (m *model) reqSettingsDialog(c ui.C) {
	ui.Modal(c, &m.reqSettingsOpen, "请求设置", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "超时（秒）").Muted()
				ui.TextField(c, &m.timeoutText, "超时秒数", "30").Width(120)
			})
			ui.Text(c, "应用于所有请求；留空或 0 恢复默认 30 秒。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.reqSettingsOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				m.reqSettingsOpen = false
				c.After(func() {
					n := 0
					if v := strings.TrimSpace(m.timeoutText); v != "" {
						parsed, err := strconv.Atoi(v)
						if err != nil || parsed <= 0 {
							m.toaster.Show("无效的超时", "请输入正整数秒数", ui.ToastError)
							return
						}
						n = parsed
					}
					m.timeoutSec = n
					m.timeoutText = strconv.Itoa(n)
					m.persist()
					if n > 0 {
						m.toaster.Show("请求设置已保存", "超时 "+strconv.Itoa(n)+" 秒", ui.ToastSuccess)
					} else {
						m.toaster.Show("请求设置已保存", "超时恢复默认 30 秒", ui.ToastSuccess)
					}
				})
			}
		})
	})
}

var proxyModes = []string{"auto", "system", "manual", "none"}

func proxyModeLabel(mode string) string {
	switch mode {
	case "system":
		return "系统代理"
	case "manual":
		return "手动"
	case "none":
		return "直连"
	}
	return "自动"
}

// openConnSettings fills the dialog's drafts from the live connection
// settings; Save applies them and Cancel leaves the live values alone.
func (m *model) openConnSettings() {
	m.tlsSkipDraft = m.tlsSkipVerify
	m.tlsCADraft = m.tlsCACert
	m.proxyModeDraft = normalizeProxyMode(m.proxyMode)
	m.proxyURLDraft = m.proxyURL
	m.connSettingsOpen = true
}

// connSettingsDialog edits TLS trust and the proxy every send uses. The
// choices apply to the request client and its system-proxy fallback alike.
func (m *model) connSettingsDialog(c ui.C) {
	ui.Modal(c, &m.connSettingsOpen, "连接设置", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, "TLS").Muted().FontSize(12)
			ui.Checkbox(c, &m.tlsSkipDraft, "跳过证书校验（仅用于自签名测试环境）")
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "自定义 CA").Muted()
				ui.TextField(c, &m.tlsCADraft, "证书路径", "留空使用系统信任的根证书").Grow(1)
				if ui.Button(c, "选择…").Small().Outline().Icon(icoFolder).Clicked() {
					if files, err := app.OpenFiles(app.OpenFileOptions{
						Title:   "选择 CA 证书",
						Filters: []app.FileFilter{{Name: "证书", Pattern: "*.pem;*.crt;*.cer"}},
					}); err == nil && len(files) > 0 {
						c.After(func() {
							m.tlsCADraft = files[0]
							if m.inv != nil {
								m.inv.Invalidate()
							}
						})
					}
				}
			})
			ui.Text(c, "自定义 CA 会追加到系统根证书，而不是替换它。").Muted().FontSize(12)
			ui.Text(c, "代理").Muted().FontSize(12)
			ui.Choice(c, &m.proxyModeDraft, proxyModes, proxyModeLabel)
			if m.proxyModeDraft == "manual" {
				ui.TextField(c, &m.proxyURLDraft, "代理地址", "http://127.0.0.1:7897")
			}
			ui.Text(c, "自动：先直连，失败后尝试系统代理；系统代理：始终走系统设置；直连：从不使用代理。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.connSettingsOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				mode := normalizeProxyMode(m.proxyModeDraft)
				if _, err := proxyFuncFor(mode, m.proxyURLDraft); err != nil {
					m.toaster.Show("代理设置无效", err.Error(), ui.ToastError)
					return
				}
				ca := strings.TrimSpace(m.tlsCADraft)
				if _, err := buildTLSConfig(&outgoing{TLSCACert: ca, TLSSkipVerify: m.tlsSkipDraft}); err != nil {
					m.toaster.Show("CA 证书无效", err.Error(), ui.ToastError)
					return
				}
				m.tlsSkipVerify = m.tlsSkipDraft
				m.tlsCACert = ca
				m.proxyMode = mode
				m.proxyURL = strings.TrimSpace(m.proxyURLDraft)
				m.connSettingsOpen = false
				m.persist()
				m.toaster.Show("连接设置已保存", "TLS 与代理将应用于后续请求", ui.ToastSuccess)
			}
		})
	})
}

// openHistorySettings fills the history dialog's drafts from the live values.
func (m *model) openHistorySettings() {
	m.historyKeepText = strconv.Itoa(m.historyKeep)
	m.historyBodyText = strconv.Itoa(m.historyBodyKiB)
	m.historySaveHeaders = !m.historySkipHeaders
	m.historySaveBody = !m.historySkipBody
	m.historyRedact = !m.historyNoRedact
	m.historySettingsOpen = true
}

// historySettingsDialog edits how much response the history file keeps.
func (m *model) historySettingsDialog(c ui.C) {
	ui.Modal(c, &m.historySettingsOpen, "历史设置", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "保留快照条数").Muted()
				ui.TextField(c, &m.historyKeepText, "条数", "50").Width(100)
				ui.Text(c, "最近多少条历史保留响应").Muted().FontSize(12)
			})
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "单条正文上限").Muted()
				ui.TextField(c, &m.historyBodyText, "KiB", "128").Width(100)
				ui.Text(c, "KiB，超出部分截断").Muted().FontSize(12)
			})
			ui.Checkbox(c, &m.historySaveHeaders, "保存响应头")
			ui.Checkbox(c, &m.historySaveBody, "保存响应体")
			ui.Checkbox(c, &m.historyRedact, "自动脱敏 Authorization / Cookie")
			ui.Text(c, "关闭响应头或响应体可缩小 data.json；历史仍会保留状态码与耗时。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.historySettingsOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				keep, ok := parseSettingInt(m.historyKeepText, 0, 500)
				if !ok {
					m.toaster.Show("历史设置无效", "保留条数应为 0～500，0 表示默认 50", ui.ToastError)
					return
				}
				body, ok := parseSettingInt(m.historyBodyText, 0, 10240)
				if !ok {
					m.toaster.Show("历史设置无效", "正文上限应为 0～10240 KiB，0 表示默认 128 KiB", ui.ToastError)
					return
				}
				m.historyKeep = keep
				m.historyBodyKiB = body
				m.historySkipHeaders = !m.historySaveHeaders
				m.historySkipBody = !m.historySaveBody
				m.historyNoRedact = !m.historyRedact
				m.historySettingsOpen = false
				m.trimHistoryResponses()
				m.persist()
				m.toaster.Show("历史设置已保存", fmt.Sprintf("保留 %d 条 / 单条 %d KiB", m.historyResponseLimit(), m.historyBodyLimit()/1024), ui.ToastSuccess)
			}
		})
	})
}

// parseSettingInt parses a settings field, where empty or 0 means "use the
// default" and anything else must fall inside [0, max].
func parseSettingInt(text string, minValue, maxValue int) (int, bool) {
	v := strings.TrimSpace(text)
	if v == "" {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < minValue || n > maxValue {
		return 0, false
	}
	return n, true
}

// cookiesDialog lists the live cookie session and offers a one-click wipe.
// Values stay masked until the reader asks to see them.
func (m *model) cookiesDialog(c ui.C) {
	ui.Modal(c, &m.cookiesOpen, "Cookie 管理", func() {
		rows := m.jar.list()
		theme := c.Theme()
		ui.Column(c).Gap(8).Height(320).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("本次会话共 %d 条 Cookie", len(rows))).Muted().FontSize(12).Grow(1)
				if len(rows) > 0 {
					label := "显示值"
					if m.cookiesReveal {
						label = "隐藏值"
					}
					if ui.Button(c, label).Small().Ghost().Clicked() {
						m.cookiesReveal = !m.cookiesReveal
					}
				}
			})
			if len(rows) == 0 {
				ui.Row(c).Grow(1).Center().Children(func() {
					ui.Text(c, "还没有 Cookie。收到带 Set-Cookie 的响应后会自动保存。").Muted().FontSize(12)
				})
			} else {
				ui.Column(c).Grow(1).Clip().Border(1, theme.Border).Radius(theme.Metrics.RadiusSurface).Background(theme.Card).Children(func() {
					ui.Scroll(c).Grow(1).Children(func() {
						for _, ck := range rows {
							value := maskedSecret
							if m.cookiesReveal {
								value = ck.Value
							}
							flags := ""
							if ck.Secure {
								flags += "Secure "
							}
							if ck.HTTPOnly {
								flags += "HttpOnly"
							}
							expires := "会话"
							if !ck.Session {
								expires = ck.Expires.Format("01-02 15:04")
							}
							ui.Row(c).PadX(10).PadY(5).Gap(8).Items(ui.Center).Children(func() {
								ui.Column(c).Gap(2).Width(210).Children(func() {
									ui.Text(c, ck.Name).Mono().FontSize(12).Bold().Ellipsis()
									ui.Text(c, cookieDomainLabel(ck.Domain, ck.Path)).Muted().FontSize(11).Ellipsis()
								})
								ui.Text(c, value).Mono().FontSize(12).Grow(1).Ellipsis()
								ui.Text(c, flags+" "+expires).Muted().FontSize(11).Width(110).Ellipsis()
							})
						}
					})
				})
			}
			ui.Text(c, "Cookie 仅在本次运行内有效，不会写入 data.json。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "清空全部").Destructive().Disabled(len(m.jar.list()) == 0).Clicked() {
				m.jar.clear()
				m.cookiesReveal = false
				m.toaster.Show("Cookie 已清空", "后续请求不再携带旧会话", ui.ToastSuccess)
			}
			if ui.Button(c, "关闭").Clicked() {
				m.cookiesOpen = false
			}
		})
	})
}

// aboutDialog shows the app's identity: version, shortcuts, where the data
// lives, and the way to the repository.
func (m *model) aboutDialog(c ui.C) {
	ui.Modal(c, &m.aboutOpen, "关于 "+appName, func() {
		theme := c.Theme()
		ui.Column(c).Gap(12).Children(func() {
			ui.Row(c).Gap(12).Items(ui.Center).Children(func() {
				ui.Row(c).Size(48, 48).Radius(12).Background(theme.Primary).Center().Children(func() {
					ui.Icon(c, icoSend).Color(theme.PrimaryForeground)
				})
				ui.Column(c).Gap(2).Children(func() {
					ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, appName).FontSize(20).Bold()
						ui.Text(c, "v"+appVersion).Muted().Mono().FontSize(13)
					})
					ui.Text(c, "Postman 风格的 API 调试工具（Go，GPU 渲染，无 WebView）").Muted().FontSize(12)
				})
			})
			ui.Row(c).Gap(6).Items(ui.Start).Children(func() {
				ui.Text(c, "快捷键").Muted().FontSize(12).Width(64)
				ui.Wrap(c, "Ctrl+Enter 发送 · Ctrl+S 保存 · Ctrl+T 新标签 · Ctrl+W 关标签 · Ctrl+N 新请求 · Ctrl+B 格式化 JSON").FontSize(12).Grow(1)
			})
			ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, "数据目录").Muted().FontSize(12).Width(64)
				ui.Text(c, storeFile()).Mono().FontSize(12).Grow(1).Ellipsis()
			})
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "GitHub 主页").Outline().Icon(icoGithub).Clicked() {
				c.After(func() { _ = app.OpenURL(repoURL) })
			}
			if ui.Button(c, "关闭").Clicked() {
				m.aboutOpen = false
			}
		})
	})
}

// deleteCollDialog stands between the 删除 menu item and deleteCollection:
// a saved request is the user's work, and a stray click must not take it.
func (m *model) deleteCollDialog(c ui.C) {
	name := "该收藏"
	if m.deleteCollIdx >= 0 && m.deleteCollIdx < len(m.collections) {
		name = "「" + m.collections[m.deleteCollIdx].Name + "」"
	}
	ui.Modal(c, &m.deleteCollOpen, "删除收藏", func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, "确定要删除收藏 "+name+" 吗？").FontSize(13)
			ui.Text(c, "删除后无法撤销；它所在的分组不受影响。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.deleteCollOpen = false
			}
			if ui.Button(c, "删除").Destructive().Clicked() {
				idx := m.deleteCollIdx
				m.deleteCollOpen = false
				c.After(func() { m.deleteCollection(idx) })
			}
		})
	})
}

// varDialog shows the picked response value and the variable name it will be
// saved under in the active environment.
func (m *model) varDialog(c ui.C) {
	ui.Modal(c, &m.varOpen, "存为环境变量", func() {
		theme := c.Theme()
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "值").Muted()
				ui.Text(c, m.varValue).Mono().Grow(1).Ellipsis()
			})
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "变量名").Muted()
				ui.TextField(c, &m.varName, "变量名", "token").Grow(1)
			})
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "存入环境").Muted()
				ui.Choice(c, &m.varEnv, m.envSetNames(), nil)
				ui.Text(c, "引用：{{"+m.varName+"}}").Muted().Mono().FontSize(12).Grow(1).Ellipsis()
			})
			_ = theme
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.varOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				m.varOpen = false
				c.After(func() { m.saveEnvVar(m.varName, m.varValue) })
			}
		})
	})
}

// dataDirDialog asks where the store should live and moves the app over. The
// new location comes from the system folder picker — nothing to type.
func (m *model) dataDirDialog(c ui.C) {
	ui.Modal(c, &m.dataDirOpen, "数据目录", func() {
		theme := c.Theme()
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "当前").Muted()
				ui.Text(c, storeFile()).Mono().FontSize(12).Grow(1).Ellipsis()
			})
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "选择文件夹…").Icon(icoFolder).Clicked() {
					if dir, err := app.OpenDirectory(app.OpenDirectoryOptions{Title: "选择数据目录"}); err == nil && dir != "" {
						picked := filepath.Join(dir, "data.json")
						c.After(func() {
							m.dataDirNew = picked
							if m.inv != nil {
								m.inv.Invalidate()
							}
						})
					}
				}
				if ui.Button(c, "恢复默认位置").Small().Ghost().Clicked() {
					c.After(func() {
						m.dataDirNew = storePath()
						if m.inv != nil {
							m.inv.Invalidate()
						}
					})
				}
			})
			// what the picker chose, or a hint that nothing is chosen yet
			if m.dataDirNew != "" {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, "✓").Color(theme.Success).Bold()
					ui.Text(c, m.dataDirNew).Mono().FontSize(12).Grow(1).Ellipsis()
				})
			} else {
				ui.Text(c, "先从电脑里选一个文件夹，data.json 会放在里面。").Muted().FontSize(12)
			}
			ui.Text(c, "切换后立即从新位置读取，原目录的文件保留不动。").Muted().FontSize(12)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.dataDirOpen = false
			}
			if ui.Button(c, "切换并重新加载").Disabled(m.dataDirNew == "").Clicked() {
				m.dataDirOpen = false
				c.After(func() {
					if err := m.switchDataDir(m.dataDirNew); err != nil {
						m.toaster.Show("切换失败", err.Error(), ui.ToastError)
						return
					}
					m.toaster.Show("数据目录已切换", storeFile(), ui.ToastSuccess)
				})
			}
		})
	})
}

// updateModal shows a found release: what changed, and two ways to get it —
// the release page in a browser, or the asset downloaded into Downloads.
func (m *model) updateModal(c ui.C) {
	ui.Modal(c, &m.updateOpen, "发现新版本", func() {
		info := m.updateInfo
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "当前版本").Muted()
				ui.Text(c, "v"+appVersion).Mono()
				ui.Text(c, "→").Muted()
				ui.Text(c, info.version).Mono().Bold().Color(c.Theme().Primary)
			})
			if info.notes != "" {
				notes := plainNotes(info.notes, 600)
				ui.Paragraph(c, notes, 6).Muted()
			}
			if info.assetName != "" {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, "安装包").Muted()
					ui.Text(c, info.assetName).Mono()
					if info.size > 0 {
						ui.Text(c, "("+formatSize(int(info.size))+")").Muted().FontSize(12)
					}
				})
			}
			if m.dlKey != "" {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Spinner(c)
					ui.Text(c, "下载中…").Muted().FontSize(12)
				})
			}
			if m.updateReady {
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, "✓").Bold().Color(c.Theme().Success)
					ui.Text(c, "更新完成，重启后生效").FontSize(13)
				})
			}
		})
	}, func() {
		info := m.updateInfo
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if info.url != "" {
				if ui.Button(c, "打开发布页").Outline().Clicked() {
					c.After(func() { _ = app.OpenURL(info.url) })
				}
			}
			if m.updateReady {
				if ui.Button(c, "立即重启").Clicked() {
					c.After(func() { restartApp() })
				}
			} else if info.assetURL != "" && m.dlKey == "" {
				if ui.Button(c, "立即更新").Clicked() {
					m.dlSeq++
					info := m.updateInfo
					m.dlInfo = info
					c.After(func() { m.dlKey = fmt.Sprintf("%s#%d", info.assetURL, m.dlSeq) })
				}
			}
			if ui.Button(c, "关闭").Ghost().Clicked() {
				m.updateOpen = false
			}
		})
	})
}

// importDialog pastes a cURL command and parses it into the editor.
func (m *model) importDialog(c ui.C) {
	ui.Modal(c, &m.importOpen, "导入 cURL", func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "粘贴 cURL 命令（支持 bash 与 cmd 的引号和续行）：").Muted()
			ui.TextArea(c, &m.importText, "cURL命令", "curl 'https://api.example.com/users' -H 'Content-Type: application/json'").Height(160).Mono()
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.importOpen = false
			}
			if ui.Button(c, "解析并导入").Clicked() {
				req, err := parseCurl(m.importText)
				if err != nil {
					m.toaster.Show("导入失败", err.Error(), ui.ToastError)
					return
				}
				m.importOpen = false
				m.applyCurlImport(req)
			}
		})
	})
}

// confirmDialog asks before wiping the history.
func (m *model) confirmDialog(c ui.C) {
	ui.Modal(c, &m.confirmOpen, "清空历史", func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "确定要清空全部历史记录吗？此操作无法撤销。").Muted()
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.confirmOpen = false
			}
			if ui.Button(c, "清空").Destructive().Clicked() {
				m.confirmOpen = false
				m.clearHistory()
			}
		})
	})
}

// groupDialog names a new folder, or a new name for one.
func (m *model) groupDialog(c ui.C) {
	title := "新建分组"
	if m.groupRename != "" {
		title = "重命名分组"
	}
	ui.Modal(c, &m.groupOpen, title, func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "分组名称：").Muted()
			ui.TextField(c, &m.groupName, "名称", "例如 用户服务").AutoFocus()
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.groupOpen = false
			}
			if ui.Button(c, "确定").Clicked() {
				m.confirmGroupDialog()
			}
		})
	})
}

// groupAuthDialog edits the folder's auth: the editing copy is committed only
// by 保存, so 取消 (or the modal's close) leaves the stored auth alone.
func (m *model) groupAuthDialog(c ui.C) {
	ui.Modal(c, &m.groupAuthOpen, "分组鉴权 · "+m.groupAuthPath, func() {
		a := &m.groupAuthDraft
		ui.Column(c).Gap(10).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "类型").Muted().FontSize(12)
				ui.Choice(c, &a.Type, groupAuthTypes, groupAuthTypeLabel)
				ui.Text(c, "分组成员在“认证”页保持 无 时继承这里，自己的选择优先。").Muted().FontSize(12).Grow(1).Ellipsis()
			})
			switch a.Type {
			case "basic":
				ui.Row(c).Gap(8).Children(func() {
					ui.TextField(c, &a.Username, "用户名", "username").Grow(1)
					ui.TextField(c, &a.Password, "密码", "••••••").Grow(1).Secure()
				})
			case "bearer":
				ui.TextField(c, &a.Token, "Token", "粘贴访问令牌，可用 {{变量}}").Secure()
			case "apikey":
				ui.Row(c).Gap(8).Children(func() {
					ui.TextField(c, &a.Key, "头名", "X-API-Key").Width(220)
					ui.TextField(c, &a.Value, "值", "").Grow(1).Secure()
				})
			case "oauth2":
				grant := normalizeOAuthGrant(a.OAuthGrant)
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.Text(c, "授权方式").Muted().FontSize(12)
					ui.Choice(c, &a.OAuthGrant, oauthGrants, oauthGrantLabel)
					ui.Choice(c, &a.OAuthAuthStyle, oauthAuthStyles, oauthAuthStyleLabel)
					ui.TextField(c, &a.OAuthClientID, "Client ID", "client id").Grow(1)
					ui.TextField(c, &a.OAuthClientSecret, "Client Secret", "secret").Grow(1).Secure()
				})
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					if grant == "authorization_code" {
						ui.TextField(c, &a.OAuthAuthURL, "授权地址", "https://example.com/oauth/authorize").Grow(1)
					}
					ui.TextField(c, &a.OAuthTokenURL, "Token URL", "https://example.com/oauth/token").Grow(1)
				})
				ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
					ui.TextField(c, &a.OAuthScope, "Scope", "read write").Grow(1)
					if grant == "authorization_code" {
						ui.TextField(c, &a.OAuthRedirect, "回调地址", "留空自动使用本机随机端口").Width(300)
					}
					if grant == "password" {
						ui.TextField(c, &a.OAuthUser, "用户名", "username").Width(180)
						ui.TextField(c, &a.OAuthPass, "密码", "").Width(180).Secure()
					}
				})
			case "none":
				ui.Text(c, "不发送认证头；该分组会阻断上级分组与集合的鉴权，成员仍可自行选择认证。").Muted().FontSize(12)
			default:
				ui.Text(c, "未设置自己的鉴权：成员沿用上级分组，直到某个分组或请求给出配置。").Muted().FontSize(12)
			}
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.groupAuthOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				m.confirmGroupAuthDialog()
			}
		})
	})
}

// connHeadersDialog edits the auth and extra headers the WebSocket/SSE
// handshake carries. They are session-only, like the connection URL.
func (m *model) connHeadersDialog(c ui.C) {
	ui.Modal(c, &m.connHeadersOpen, "连接请求头与认证", func() {
		ui.Column(c).Gap(8).Height(380).Children(func() {
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "认证").Muted().FontSize(12)
				ui.Choice(c, &m.connAuth.Type, connAuthTypes, authTypeLabel)
				switch m.connAuth.Type {
				case "basic":
					ui.TextField(c, &m.connAuth.Username, "用户名", "username").Grow(1)
					ui.TextField(c, &m.connAuth.Password, "密码", "••••••").Grow(1).Secure()
				case "bearer":
					ui.TextField(c, &m.connAuth.Token, "Token", "粘贴访问令牌").Grow(1).Secure()
				case "apikey":
					ui.TextField(c, &m.connAuth.Key, "头名", "X-API-Key").Width(180)
					ui.TextField(c, &m.connAuth.Value, "值", "").Grow(1).Secure()
				default:
					ui.Text(c, "OAuth2 可添加 Authorization 请求头；下面的表格与设置里的代理/TLS 一起作用于握手。").Muted().FontSize(12).Grow(1).Ellipsis()
				}
			})
			m.kvPanel(c, c.Theme(), &m.connHeaderList, &m.connHeaders, "添加请求头", "连接请求头", &m.connBulkEdit, &m.connBulkText)
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Children(func() {
			if ui.Button(c, "完成").Clicked() {
				m.connHeadersOpen = false
			}
		})
	})
}

// envDialog renames the environment set the dialog was opened for.
func (m *model) envDialog(c ui.C) {
	ui.Modal(c, &m.envOpen, "重命名环境", func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "环境名称：").Muted()
			ui.TextField(c, &m.envName, "名称", "例如 开发").AutoFocus()
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.envOpen = false
			}
			if ui.Button(c, "确定").Clicked() {
				m.confirmEnvDialog()
			}
		})
	})
}

func (m *model) saveDialog(c ui.C) {
	title := "保存到收藏"
	if _, editing := m.editingEntry(); editing {
		title = "保存修改"
	}
	ui.Modal(c, &m.saveOpen, title, func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "接口名：").Muted()
			ui.TextField(c, &m.saveName, "接口名", "我的请求").AutoFocus()
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Text(c, "分组").Muted()
				ui.Select(c, &m.saveGroup, m.saveOptions, nil)
			})
		})
	}, func() {
		ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
			if ui.Button(c, "取消").Outline().Clicked() {
				m.saveOpen = false
			}
			if ui.Button(c, "保存").Clicked() {
				m.confirmSaveDialog()
			}
		})
	})
}

// confirmSaveDialog applies the save dialog: the entry being edited is updated
// in place, anything else is appended.
func (m *model) confirmSaveDialog() {
	name := strings.TrimSpace(m.saveName)
	if name == "" {
		name = m.t().method + " " + m.t().url
	}
	group := ""
	if m.saveGroup != "未分组" {
		group = m.saveGroup
	}
	m.saveOpen = false
	s := m.t().toSaved(name)
	s.Group = group
	if _, editing := m.editingEntry(); editing {
		m.collections[m.t().editing] = s
		m.toaster.Show("已保存修改", name, ui.ToastSuccess)
	} else {
		m.collections = append(m.collections, s)
		m.t().editing = len(m.collections) - 1 // the tab now owns the entry: the next save updates it
		m.toaster.Show("已保存", name, ui.ToastSuccess)
	}
	m.rebuildCollRows()
	m.persist()
}

// openVarDialog prefills the save-as-variable dialog from a response JSON
// row: the name comes from the node's path, the value from the node itself.
func (m *model) openVarDialog(row int) {
	path, leaf, ok := m.t().jsonPathOf(row)
	if !ok {
		return
	}
	m.varName = varNameFor(path, leaf)
	m.varValue = m.t().jsonRows[row].jsonRawValue()
	m.varEnv = m.activeEnvName
	m.varOpen = true
}

// openDataDirDialog opens the switch dialog with nothing chosen yet: the
// location comes from the folder picker or the 恢复默认位置 button.
func (m *model) openDataDirDialog() {
	m.dataDirNew = ""
	m.dataDirOpen = true
}

// switchDataDir points the store at dir and reloads everything from it. The
// current state is checkpointed into the old location first, and the pointer
// file makes the choice survive restarts. An empty dir restores the default.
func (m *model) switchDataDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = storePath() // back to the default location
	}
	if !strings.HasSuffix(strings.ToLower(dir), ".json") {
		dir = filepath.Join(dir, "data.json") // the dialog asks for a directory
	}
	if dir == storeFile() {
		return nil
	}
	m.persist() // checkpoint into the old location
	if dir == storePath() {
		saveLocationOverride("")
	} else {
		saveLocationOverride(dir)
	}
	dataPath = dir
	if m.jar != nil {
		m.jar.clear() // cookies belong to the workspace that set them
	}
	m.applyStore(loadStore())
	return nil
}
