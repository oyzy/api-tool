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
			ui.Text(c, fmt.Sprintf("共 %d 行数据，集合将运行 %d × %d = %d 次。",
				len(m.dataRunRows), len(m.dataRunIndices), len(m.dataRunRows),
				len(m.dataRunIndices)*len(m.dataRunRows))).FontSize(13)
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
	m.applyStore(loadStore())
	return nil
}
