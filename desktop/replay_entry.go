package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// replayWindowForEntry is the window the inspector offers a target from. It is
// the same intersection commonReplay computes, narrowed to the sources that can
// take part: a source without a buffer, or one still showing live, makes the
// whole answer refuse rather than shrinking the window behind the user's back.
//
// The window is in event time, which is what a seek transaction asks for; the
// per-source conversion to a player position stays inside the transaction.
func (a *appState) replayWindowForEntry() (start, end time.Duration, err error) {
	if len(a.items) == 0 {
		return 0, 0, fmt.Errorf("%s", a.tr("no source is in the session", "会话里还没有来源"))
	}
	sources := make([]replaySource, 0, len(a.items))
	for index, it := range a.items {
		runner := a.runnerFor(it)
		if runner == nil {
			return 0, 0, fmt.Errorf(a.tr("%s is not buffering, so it cannot be seeked", "%s 没有在缓冲，无法定位回放"), a.name(it))
		}
		if it.replay == nil {
			return 0, 0, fmt.Errorf(
				a.tr(
					"%s is live; only sources showing a recording can be seeked together",
					"%s 还在直播；只有正在显示录像的来源才能一起定位回放",
				),
				a.name(it),
			)
		}
		sources = append(sources, replaySource{index: index, runner: runner})
	}
	return a.commonReplay(sources)
}

// parseSeekOffset reads how far into the window to go. A bare number is
// seconds, and a trailing "s" is accepted because the field is small and the
// habit of typing one is common.
func parseSeekOffset(text string) (time.Duration, error) {
	return parseSeekOffsetWith(text, nil)
}

func (a *appState) parseSeekOffset(text string) (time.Duration, error) {
	return parseSeekOffsetWith(text, a.tr)
}

func parseSeekOffsetWith(text string, translate func(string, string) string) (time.Duration, error) {
	tr := func(en, zh string) string {
		if translate == nil {
			return en
		}
		return translate(en, zh)
	}
	trimmed := strings.TrimSpace(text)
	trimmed = strings.TrimSuffix(trimmed, "s")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return 0, fmt.Errorf("%s", tr("type how many seconds into the window to go", "请输入要定位到窗口内的第几秒"))
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil {
		return 0, fmt.Errorf(tr("%q is not a number of seconds", "%q 不是有效的秒数"), text)
	}
	offset, ok := durationFromSeconds(value)
	if !ok {
		return 0, fmt.Errorf(tr("%q is not a number of seconds", "%q 不是有效的秒数"), text)
	}
	return offset, nil
}

// requestReplaySeek is what the inspector's Seek button calls. It checks the
// window, converts the typed offset into an event time, and hands the request to
// the transaction the rest of the phase already uses: the authorisation, the
// identity check at commit and the account all stay where they are.
//
// A request made while another transaction is preparing is refused here as well
// as by startSeekTxn, so a disabled button is a courtesy rather than the only
// guard.
func (a *appState) requestReplaySeek() string {
	a.seekMu.Lock()
	busy := a.seek != nil
	a.seekMu.Unlock()
	if busy {
		return a.tr("a replay is already being prepared; wait for it to finish", "已经有一个回放正在准备；请等它完成")
	}
	start, end, err := a.replayWindowForEntry()
	if err != nil {
		return err.Error()
	}
	offset, err := a.parseSeekOffset(a.seekText)
	if err != nil {
		return err.Error()
	}
	target := start + offset
	if target < start || target >= end {
		return fmt.Sprintf(
			a.tr("%s is outside the window %s..%s", "%s 超出窗口 %s..%s"),
			formatEvent(target), formatEvent(start), formatEvent(end),
		)
	}
	if err := a.startSeekTxn(a.items, target); err != nil {
		return err.Error()
	}
	return fmt.Sprintf(a.tr("asked every replaying source for %s", "已请求所有回放来源定位到 %s"), formatEvent(target))
}
