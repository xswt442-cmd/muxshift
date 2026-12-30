// The workspace rail is the thinnest navigation the window can have: pages that
// each show real state, and no button for anything that does not work yet.
package main

import (
	"fmt"
	"log"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/core"
)

// workspace is the page the window shows below the rail.
type workspace int

const (
	// workspaceStage is the player, the transport row and any web panel: what
	// the window was before there was a rail.
	workspaceStage workspace = iota
	// workspaceSources lists every source with the player behind it. It takes
	// the place of the cards the stage page used to carry.
	workspaceSources
	// workspaceDiagnostics shows the session, the synchronisation state and the
	// session's own event list.
	workspaceDiagnostics
	// workspaceSettings edits the global settings. Draft values wait for Apply;
	// appearance has its own immediate save path.
	workspaceSettings
	// workspaceMixer edits the listening overlay: each source's mute, its level
	// and one solo, plus a master mute. It shapes listening, not sound.
	workspaceMixer
	// workspaceCount is the number of pages, so a scenario can walk all of them.
	workspaceCount
)

// title is the page's name on the rail.
func (w workspace) title() string {
	switch w {
	case workspaceSources:
		return "Sources"
	case workspaceDiagnostics:
		return "Diagnostics"
	case workspaceSettings:
		return "Settings"
	case workspaceMixer:
		return "Mixer"
	default:
		return "Stage"
	}
}

// sourcesPage lists every source with the state of the player behind it and the
// commands that act on that one source.
func (a *appState) sourcesPage() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Gap(spaceSm)).Children(func() {
		a.importRow()
		ui.Text(a.tr("Sources", "来源")).Style(s.FontSize(textSubtitle), s.TextColor(colorText))
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Percent(100))).Children(func() {
			ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs)).Children(func() {
				for i, it := range a.items {
					a.sourceEntry(it, i, false)
				}
				if len(a.items) == 0 {
					ui.Column().Style(s.Padding(spaceXl, 0), s.Gap(spaceSm)).Children(func() {
						ui.Text(a.tr("No sources yet", "还没有来源")).
							Style(s.FontSize(textSubtitle), s.TextColor(colorTextDim))
						ui.Button(a.tr("Add a source", "添加来源")).Key("empty-add").
							Style(s.Width(140), s.Height(a.controlHeight())).OnClick(func() {
							a.openAddSource()
						})
					})
				}
			})
		})
	})
}

// importRow is the address field and the Add button. Enter reads the address it
// holds; the button opens the three-way chooser, because a person who has not
// typed anything yet is choosing what kind of thing they have. A failed read
// keeps the address here with a Retry: the source it never added has no card to
// retry from.
func (a *appState) importRow() {
	ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs)).Children(func() {
		ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center), s.Width(s.Percent(100))).Children(func() {
			a.field(a.importTextSig).
				Placeholder(`https://… .m3u8  or  C:\path\file.mp4`).
				OnSubmit(func() {
					a.importText = a.importTextSig.Peek()
					if a.importing == "" {
						result, _ := a.addMediaAddress(a.importText)
						a.report(result)
					}
				}).
				Key("import-url").
				Style(a.fieldStyle(s.Grow(1))...).
				Description(a.tr("a media address or an absolute file path", "媒体地址或绝对文件路径")).
				OnChange(func() { a.importText = a.importTextSig.Peek() })
			label := a.tr("Add…", "添加…")
			if a.importing != "" {
				label = fmt.Sprintf(a.tr("Reading… %.0fs", "读取中… %.0f 秒"), time.Since(a.importSince).Seconds())
			}
			add := a.primaryButton("import-add", label, 96, a.importing == "", func() {
				a.openAddSource()
			})
			if a.importing != "" {
				add.Tooltip(a.tr("the read is in flight; Cancel stops it", "正在读取；按取消可以停下"))
			} else {
				add.Tooltip(a.tr("add a file, a media address or a website", "添加文件、媒体地址或网页"))
			}
			if a.importing != "" {
				cancel := a.secondaryButton("import-cancel", a.tr("Cancel", "取消"), 76, true, func() {
					a.runCommand(command{Kind: commandCancelImport})
				})
				cancel.Tooltip(a.tr("stop reading; nothing is added", "停止读取，不会添加") + " " + shortURI(a.importing))
			}
		})
		a.importFailureNotice()
		if a.reselectSource != "" {
			if target, _, err := a.itemBySource(a.reselectSource); err == nil {
				submit := func() {
					a.reselectText = a.reselectTextSig.Peek()
					if strings.TrimSpace(a.reselectText) != "" && a.importing == "" {
						a.submitReselect(a.reselectSource)
					}
				}
				ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center), s.Width(s.Percent(100))).Children(func() {
					a.field(a.reselectTextSig).
						Placeholder(`https://… .m3u8  or  C:\path\file.mp4`).
						OnSubmit(submit).
						Key("reselect-source-" + string(a.reselectSource)).
						Style(a.fieldStyle(s.Grow(1))...).
						Description(a.tr("Choose the address for ", "为此来源选择地址：") + sourceDisplayName(target)).
						OnChange(func() { a.reselectText = a.reselectTextSig.Peek() })
					ui.Button(a.tr("Cancel", "取消")).Key("reselect-cancel").Style(s.Height(28)).OnClick(func() {
						a.reselectSource = ""
						a.reselectText = ""
						a.reselectProblem = ""
						a.reselectTextSig.Set("")
						a.invalidate()
					})
					ui.Button(a.tr("Use address", "使用地址")).Key("reselect-apply").Style(s.Height(28)).OnClick(submit)
				})
				if a.reselectSource != "" && a.reselectProblem != "" {
					ui.Text(a.reselectProblem).Style(s.FontSize(textMicro), s.TextColor(colorBad))
				}
			}
		}
	})
}

func (a *appState) submitReselect(target core.SourceID) {
	result := a.runCommand(command{Kind: commandRetry, Source: target, URI: a.reselectText})
	if result.Err != nil {
		a.reselectProblem = result.Err.Error()
		return
	}
	a.reselectSource = ""
	a.reselectText = ""
	a.reselectProblem = ""
}

func (a *appState) importFailureNotice() {
	if a.importRetryTarget() == "" {
		return
	}
	title := a.tr("Could not add ", "无法添加 ") + shortURI(a.importFailureURI)
	detail := a.importFailureErr.Error()
	ui.Column().Style(s.Width(s.Percent(100)), s.Padding(spaceXs, spaceSm), s.Gap(spaceXs), s.BorderWidth(1), s.BorderColor(colorBad), s.Radius(radiusMd)).Children(func() {
		ui.Text(title).Style(s.FontSize(textSmall), s.TextColor(colorBad), s.SingleLine(true)).Tooltip(title)
		ui.Text(a.importFailureCause(a.importFailureErr)).Style(s.FontSize(textMicro), s.TextColor(colorTextDim), s.SingleLine(true)).Tooltip(detail)
		ui.Row().Style(s.Gap(spaceXs), s.Wrap(true)).Children(func() {
			a.secondaryButton("import-retry", a.tr("Retry", "重试"), 62, true, a.retryImport)
			a.secondaryButton("import-error-open", a.tr("Details", "详情"), 66, true, func() {
				a.lastErr = a.importFailureErr
				a.errorOpen = true
			})
			a.secondaryButton("import-dismiss", a.tr("Dismiss", "关闭提示"), 76, true, func() {
				if a.lastErr != nil && a.lastErr.Error() == detail {
					a.lastErr = nil
				}
				a.importFailureURI = ""
				a.importFailureErr = nil
			})
		})
	})
}

// selectedSource is the source the inspector follows, or nil.
func (a *appState) selectedSource() (*item, int, bool) {
	it, index, err := a.itemBySource(a.selected)
	return it, index, err == nil
}

// diagnosticsPage shows what the session and the players actually report. It is
// read-only: nothing on this page changes playback.
// sourceFacts says what the player can actually tell about a source, and names
// the things it cannot. The engine reports a decoded picture size but no frame
// rate and no codec, so those stay unknown rather than guessed.
func (a *appState) sourceFacts(it *item) string {
	if it == nil {
		return a.tr("no player", "没有播放器")
	}
	parts := []string{}
	if p := rawPlayer(it.player); p != nil {
		if w, h := p.Size(); w > 0 && h > 0 {
			parts = append(parts, fmt.Sprintf("%d×%d", w, h))
		}
	}
	if it.video == "" {
		parts = append(parts, a.tr("sound only", "仅声音"))
	} else {
		parts = append(parts, a.tr("fps unknown", "帧率未知"), a.tr("codec unknown", "编码未知"))
	}
	if it.source.ID == "" {
		return a.tr("not loaded", "未载入")
	}
	return strings.Join(parts, " · ")
}

func (a *appState) diagnosticsPage() {
	snapshot := a.snapshot()
	ui.Column().Style(s.Width(s.Percent(100)), s.Padding(spaceSm, spaceMd), s.Radius(radiusCard), s.Background(colorPanel), s.BorderWidth(1), s.BorderColor(colorLineSoft), s.Gap(0)).Children(func() {
		a.diagSection(a.tr("Session", "会话"), func() {
			ui.Textf(a.tr("Session %s · Scene %s · Video %s · %s", "会话 %s · 场景 %s · 视频轨 %s · %s"),
				snapshot.Name, snapshot.Scene, pictureLine(snapshot.Picture), soundLine(snapshot.Sound)).
				Style(s.FontSize(textSmall), s.TextColor(colorText), s.FontFeatures("tnum"))
			ui.Textf(a.tr("Event time %s · Playing %t · Last command %s", "事件时间 %s · 正在播放 %t · 最近命令 %s"),
				snapshot.Event.Round(100*1e6), snapshot.Playing, snapshot.LastCommand).
				Style(s.FontSize(textSmall), s.TextColor(colorTextDim))
		})
		items := make(map[core.SourceID]*item, len(a.items))
		for _, it := range a.items {
			items[it.source.ID] = it
		}
		for i, source := range snapshot.Sources {
			a.diagSection(fmt.Sprintf("%d · %s", i+1, shortURI(source.URI)), func() {
				ui.Textf(a.tr("%s · Generation %d · Tracks %s · Ready %t · Player %t · Playing %t · %s / %s · Offset %s",
					"%s · 播放器代数 %d · 轨道 %s · 已就绪 %t · 有播放器 %t · 正在播放 %t · %s / %s · 偏移 %s"),
					source.ID, source.Generation,
					tracksLine([]core.TrackID{source.Video, source.Audio}), source.Ready,
					source.Player, source.Playing,
					source.Position.Round(100*1e6), source.Duration.Round(100*1e6), source.Offset).
					Style(s.FontSize(textSmall), s.TextColor(colorTextDim), s.FontFeatures("tnum"))
				ui.Text(a.sourceFacts(items[source.ID])).Style(s.FontSize(textMicro), s.TextColor(colorTextDim), s.FontFeatures("tnum"))
			})
		}
		if snapshot.SeekWallClock != "" {
			a.diagSection(a.tr("Seek", "定位"), func() {
				ui.Textf("seek %s · requested %s · actual %s · residual %s · window %s · at %s (wall clock)",
					snapshot.SeekSource, snapshot.SeekRequested.Round(100*1e6), snapshot.SeekActual.Round(100*1e6),
					snapshot.SeekResidual.Round(100*1e6), snapshot.SeekWindow, snapshot.SeekWallClock).
					Style(s.FontSize(textSmall), s.TextColor(colorTextDim), s.FontFeatures("tnum"))
			})
		}
		if a.syncNote != "" {
			a.diagSection(a.tr("Sync", "同步"), func() {
				ui.Text(a.syncNote).Style(s.FontSize(textSmall), s.TextColor(colorTextDim))
			})
		}
		// P5: the browser's way in. The code is short-lived on purpose; making a
		// new one never closes the listener a paired browser already uses.
		a.diagSection(a.tr("Browser handoff", "浏览器接入"), func() {
			switch {
			case a.handoffErr != "":
				ui.Text(a.handoffErr).Style(s.FontSize(textSmall), s.TextColor(colorBad), s.SingleLine(true))
			default:
				ui.Row().Style(s.Gap(spaceXs), s.Align(s.Center)).Children(func() {
					ui.Text(a.handoff.codeLine()).Style(s.FontSize(textSmall), s.TextColor(colorText), s.FontFeatures("tnum"))
					a.diagButton("handoff-new-code", a.tr("New code", "换一个码"), 104, false, func() {
						if a.handoff != nil && a.handoff.rotate() != "" {
							log.Printf("handoff: made a new pairing code")
						}
					})
				})
				ui.Text(a.tr("load the unpacked extension in Edge or Chrome, open its popup and pair once with the code above", "在 Edge 或 Chrome 里加载解包扩展，打开弹窗，用上面的码配对一次")).
					Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
			}
		})
		if rows := a.dvrRows(); len(rows) > 0 {
			a.diagSection(a.tr("Replay buffers (live)", "回放缓存（实时）"), func() {
				for _, row := range rows {
					ui.Text(row).Style(s.FontSize(textSmall), s.TextColor(colorText), s.FontFeatures("tnum"))
				}
				ui.Text(a.budgetLine()).Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
				a.diagButton("dvr-cleanup", a.tr("Forget recordings nothing plays", "清掉没有在播放的录制"), 268, true,
					func() { a.cleanupDVR() })
				if a.dvrNote != "" {
					ui.Text(a.tr("last cleanup: ", "上次清理：")+a.dvrNote).Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
				}
			})
		}
		a.diagSection(a.tr("Background work", "后台任务"), func() {
			count, last := a.backgroundFailures()
			line := fmt.Sprintf("%d failure(s) this run · %s", count, last.line())
			if count == 0 {
				line = a.tr("nothing has failed in the background this run", "这次运行没有后台失败")
			}
			ui.Text(line).Style(s.FontSize(textSmall), s.TextColor(colorText))
			ui.Text(a.tr("the status bar notice can be dismissed; this count keeps the record", "状态条上的提示可以关掉，这里的计数会保留")).
				Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
		})
		a.diagSection(a.tr("Session events", "会话事件"), func() {
			events := a.session.Events()
			start := 0
			if len(events) > 12 {
				start = len(events) - 12
			}
			ui.Column().Style(s.Width(s.Percent(100)), s.Padding(spaceSm, spaceMd), s.Radius(radiusSm), s.Background(colorBg)).Children(func() {
				for _, event := range events[start:] {
					ui.Textf("%3d · %s · %s", event.Seq, event.Kind, event.Object).
						Style(s.FontSize(textMicro), s.TextColor(colorTextDim), s.FontFeatures("tnum"))
				}
			})
		})
	})
}

// diagButton is the diagnostics page's one secondary action: raised, quiet,
// and warning-tinted only while the pointer is on a destructive one.
func (a *appState) diagButton(key, label string, width float32, warning bool, onClick func()) ui.Element {
	hoverInk := colorText
	if warning {
		hoverInk = colorWarn
	}
	button := a.controlFrame(key, width,
		s.Background(colorPanel2), s.TextColor(colorText),
		s.Hover(s.Background(colorHover), s.TextColor(hoverInk)),
		s.Pressed(s.Background(colorPressed), s.TextColor(colorText)),
	)
	button.Children(func() {
		ui.Text(label).Style(s.FontSize(textSmall), s.FontWeight(500), s.SingleLine(true))
	})
	if onClick != nil {
		button.OnClick(onClick)
	}
	return button
}

// diagSection is one named block inside the diagnostics surface. The page is
// one continuous Inspector, not a stack of cards: a title, its facts and a
// single quiet rule.
func (a *appState) diagSection(title string, body func()) {
	ui.Column().Style(s.Width(s.Percent(100)), s.Gap(spaceXs), s.Padding(spaceSm, 0)).Children(func() {
		a.sectionTitle(title)
		body()
	})
	ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLineSoft))
}

// pictureLine renders the scene's video tracks for the diagnostics page.
func pictureLine(tracks []core.TrackID) string {
	if len(tracks) == 0 {
		return "no picture"
	}
	line := ""
	for i, track := range tracks {
		if i > 0 {
			line += " + "
		}
		line += string(track)
	}
	return line
}

// soundLine renders the scene's audio tracks for the diagnostics page.
func soundLine(levels []trackSnapshot) string {
	if len(levels) == 0 {
		return "silent"
	}
	line := ""
	for i, level := range levels {
		if i > 0 {
			line += " + "
		}
		line += fmt.Sprintf("%s@%.2f", level.Track, level.Volume)
		if level.Muted {
			line += " muted"
		}
	}
	return line
}

// eventsKind is the event list's element count guard: Core keeps a bounded
// history, so the page shows its tail and nothing more.
var _ = core.EventKind("")
