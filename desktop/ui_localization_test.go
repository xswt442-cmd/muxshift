package main

import (
	"strings"
	"testing"
	"time"
)

func TestP4CommandPromptsAreBilingualAndErrorsStayVisible(t *testing.T) {
	app := &appState{settingsState: settingsState{
		settings: settings{Language: languageZH},
	}}
	result := app.runCommand(command{Kind: commandAdd})
	if result.Err == nil {
		t.Fatal("an empty import address was accepted")
	}
	if got, want := result.Err.Error(), "没有可导入的内容：请先填写地址或文件路径"; got != want {
		t.Fatalf("Chinese import error = %q, want %q", got, want)
	}

	app.settings.Language = languageEN
	result = app.runCommand(command{Kind: commandAdd})
	if result.Err == nil || result.Err.Error() != "nothing to import: type an address or a file path first" {
		t.Fatalf("English import error = %v", result.Err)
	}

	app.settings.Language = languageZH
	app.shortcutCommand(commandShow)
	if app.lastErr == nil || !strings.Contains(app.lastErr.Error(), "未选中来源") {
		t.Fatalf("Chinese shortcut error = %v", app.lastErr)
	}
	if app.lastCommand.Message != "未选中内容" {
		t.Fatalf("Chinese shortcut message = %q", app.lastCommand.Message)
	}
}

func TestP4ReplayPromptsAreBilingual(t *testing.T) {
	app := &appState{settingsState: settingsState{
		settings: settings{Language: languageZH},
	}}
	if _, _, err := app.replayWindowForEntry(); err == nil || err.Error() != "会话里还没有来源" {
		t.Fatalf("Chinese empty-window error = %v", err)
	}

	app.seek = &seekTxn{}
	if got, want := app.requestReplaySeek(), "已经有一个回放正在准备；请等它完成"; got != want {
		t.Fatalf("Chinese busy replay message = %q, want %q", got, want)
	}

	if _, err := parseSeekOffset(""); err == nil || err.Error() != "type how many seconds into the window to go" {
		t.Fatalf("standalone English seek parser changed: %v", err)
	}
	if _, err := app.parseSeekOffset(""); err == nil || err.Error() != "请输入要定位到窗口内的第几秒" {
		t.Fatalf("localized seek parser = %v", err)
	}
}

func TestP4ReplayNoticeIsLocalizedWithoutHidingTheReason(t *testing.T) {
	app := &appState{
		settingsState: settingsState{
			settings: settings{Language: languageZH},
		},
		replayState: replayState{
			notice: replayReport{
				ID:     7,
				Event:  5 * time.Second,
				Phase:  replayRolledBack,
				Reason: "the player moved",
				Sources: []replayReportSource{{
					Source:    "source-1",
					Requested: time.Second,
					Reported:  time.Second,
					Settled:   true,
				}},
			},
		},
	}
	lines := strings.Join(app.noticeLines(), "\n")
	for _, want := range []string{
		"回放 7 · 事件 5.0s · 已回滚",
		"原因：the player moved",
		"source-1：请求 1s，报告 1s（残差 0s）",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("Chinese replay notice lacks %q:\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "position settled") {
		t.Fatalf("a rolled-back replay claims a settled frame:\n%s", lines)
	}
}

func TestP4AlignmentReportAndStatusAreLocalized(t *testing.T) {
	app := alignApp()
	app.settings.Language = languageZH
	app.lastProbe = suggestionFor("a.m3u8", "b.m3u8")
	lines := strings.Join(app.alignLines(), "\n")
	for _, want := range []string{
		"来源 2（track-2）与 来源 1（track-1）比较",
		"窗口 4s..30s",
		"峰值 0.918",
		"建议 +2.000s",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("Chinese alignment report lacks %q:\n%s", want, lines)
		}
	}
	if state := app.reportOf(app.lastProbe).state(); state != "proposed" {
		t.Fatalf("localization changed the machine state to %q", state)
	}
	if status := app.alignLine(); status != "建议 b.m3u8 使用 +2.000s（当前 +1.000s）" {
		t.Fatalf("Chinese alignment status = %q", status)
	}
	app.settings.Language = languageEN
	if status := app.alignLine(); status != "suggested +2.000s for b.m3u8 (now +1.000s)" {
		t.Fatalf("English alignment status = %q", status)
	}
	app.settings.Language = languageZH

	app.lastProbeErr = "ffprobe is not on PATH"
	app.lastProbeFail = &probeFailure{
		Reference: alignWindow{Index: 0, Source: "source-1", Track: "track-2", URI: "a.m3u8"},
		Target:    alignWindow{Index: 2, Source: "source-3", URI: "c.m3u8"},
		Reason:    app.lastProbeErr,
	}
	status := app.alignLine()
	if !strings.Contains(status, "对齐探测失败") || !strings.Contains(status, "ffprobe is not on PATH") {
		t.Fatalf("Chinese alignment status hid the failure: %q", status)
	}
}

func TestP4DVRDiagnosticsAreLocalized(t *testing.T) {
	buffer, _ := fixtureBuffer(t)
	runner := &dvrRunner{buffer: buffer}
	app := &appState{
		settingsState: settingsState{
			settings: settings{Language: languageZH},
		},
		replayState: replayState{
			budget:     builtinDVRBudget(),
			budgetFrom: "the built-in defaults",
		},
	}

	usage := runner.usageLineFor(app, "fixture/index.m3u8")
	for _, want := range []string{"缓存", "分段", "缓冲区"} {
		if !strings.Contains(usage, want) {
			t.Fatalf("Chinese DVR usage lacks %q: %s", want, usage)
		}
	}

	cleanup := dvrCleanup{
		removed: 1,
		freed:   2048,
		kept:    []string{"rec-1.ts: a player still holds it"},
	}
	cleanupLine := cleanup.lineFor(app)
	for _, want := range []string{"已移除 1 个录像", "2.0 KiB", "保留 1 个", "a player still holds it"} {
		if !strings.Contains(cleanupLine, want) {
			t.Fatalf("Chinese cleanup line lacks %q: %s", want, cleanupLine)
		}
	}
	if cleanup.line() != "removed 1 recording(s), 2.0 KiB freed; kept 1 (rec-1.ts: a player still holds it)" {
		t.Fatalf("English cleanup line changed: %s", cleanup.line())
	}
	if budget := app.budgetLine(); !strings.Contains(budget, "这是限额，不是当前用量") {
		t.Fatalf("Chinese budget line = %s", budget)
	}
}

func TestP4HandoffCodeLineIsLocalized(t *testing.T) {
	app := &appState{settingsState: settingsState{
		settings: settings{Language: languageZH},
	}}
	server := &handoffServer{
		addr:      "127.0.0.1:8731",
		code:      "123456",
		expiry:    time.Now().Add(90 * time.Second),
		translate: app.tr,
	}

	line := server.codeLine()
	for _, want := range []string{server.addr, server.code, "配对码", "后过期"} {
		if !strings.Contains(line, want) {
			t.Fatalf("Chinese handoff line lacks %q: %s", want, line)
		}
	}

	server.expiry = time.Now().Add(-time.Second)
	if expired := server.codeLine(); !strings.Contains(expired, "配对码已过期") {
		t.Fatalf("Chinese expired handoff line = %s", expired)
	}

	server.translate = nil
	if english := server.codeLine(); !strings.Contains(english, "pairing code") {
		t.Fatalf("English handoff fallback changed: %s", english)
	}
}
