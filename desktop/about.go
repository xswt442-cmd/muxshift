package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/xswt442-cmd/muxshift/desktop/internal/version"
	"github.com/xswt442-cmd/muxshift/desktop/internal/win"
)

const (
	latestReleaseURL      = "https://api.github.com/repos/xswt442-cmd/muxshift/releases/latest"
	releasePageURLPrefix  = "https://github.com/xswt442-cmd/muxshift/"
	maxLatestReleaseBytes = 1 << 20
)

// updateView is the About page's snapshot of the last check. The check runs
// off the drawing thread; the mutex keeps the page from reading a half-written
// answer.
type updateView struct {
	busy    bool
	checked bool
	latest  string
	url     string
	err     string
}

// checkForUpdates asks GitHub for the latest published release. It is a manual
// check: a window that has never opened About makes no request, and a failed
// check does not retry by itself.
func (a *appState) checkForUpdates() {
	a.updateMu.Lock()
	if a.updateBusy {
		a.updateMu.Unlock()
		return
	}
	a.updateBusy = true
	a.updateErr = ""
	a.updateMu.Unlock()
	a.invalidate()
	go func() {
		release, err := fetchLatestRelease()
		a.updateMu.Lock()
		a.updateBusy = false
		a.updateChecked = true
		if err != nil {
			a.updateErr = safeOpenError(err).Error()
			a.updateLatest = ""
			a.updateURL = ""
		} else {
			a.updateLatest = release.TagName
			a.updateURL = release.HTMLURL
			a.updateErr = ""
		}
		a.updateMu.Unlock()
		a.mainDo(func() {
			if !a.closed {
				a.invalidate()
			}
		})
	}()
}

func (a *appState) updateSnapshot() updateView {
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	return updateView{
		busy:    a.updateBusy,
		checked: a.updateChecked,
		latest:  a.updateLatest,
		url:     a.updateURL,
		err:     a.updateErr,
	}
}

type latestRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
}

func fetchLatestRelease() (latestRelease, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, latestReleaseURL, nil)
	if err != nil {
		return latestRelease{}, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "MuxShift/"+version.BuildVersion)
	client := &http.Client{Timeout: 10 * time.Second}
	defer client.CloseIdleConnections()
	response, err := client.Do(request)
	if err != nil {
		return latestRelease{}, fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return latestRelease{}, fmt.Errorf("GitHub answered %s", response.Status)
	}
	release, err := decodeLatestRelease(response.Body)
	if err != nil {
		return latestRelease{}, err
	}
	return release, nil
}

func decodeLatestRelease(body io.Reader) (latestRelease, error) {
	var release latestRelease
	if err := json.NewDecoder(io.LimitReader(body, maxLatestReleaseBytes)).Decode(&release); err != nil {
		return latestRelease{}, fmt.Errorf("GitHub sent an unreadable answer: %w", err)
	}
	if release.TagName == "" {
		return latestRelease{}, fmt.Errorf("GitHub did not name a release")
	}
	if !validReleasePageURL(release.HTMLURL) {
		return latestRelease{}, errors.New("GitHub sent a release page outside the MuxShift repository")
	}
	return release, nil
}

func validReleasePageURL(address string) bool {
	return strings.HasPrefix(address, releasePageURLPrefix)
}

type parsedVersion struct {
	core       [3]int
	prerelease []string
}

// compareVersions orders semantic versions. Build metadata is ignored and a
// prerelease is older than its release, so 0.0.5-dev precedes 0.0.5.
func compareVersions(current, latest string) (int, error) {
	a, err := parseVersion(current)
	if err != nil {
		return 0, err
	}
	b, err := parseVersion(latest)
	if err != nil {
		return 0, err
	}
	for i := range a.core {
		if a.core[i] < b.core[i] {
			return -1, nil
		}
		if a.core[i] > b.core[i] {
			return 1, nil
		}
	}
	return comparePrerelease(a.prerelease, b.prerelease), nil
}

func parseVersion(value string) (parsedVersion, error) {
	var out parsedVersion
	original := value
	value = strings.TrimSpace(strings.TrimPrefix(value, "v"))
	main, build, hasBuild := strings.Cut(value, "+")
	if hasBuild && (build == "" || strings.Contains(build, "+") || !validVersionIdentifiers(build, false)) {
		return out, fmt.Errorf("%q is not a semantic version", original)
	}
	core, prerelease, hasPrerelease := strings.Cut(main, "-")
	if hasPrerelease && (prerelease == "" || !validVersionIdentifiers(prerelease, true)) {
		return out, fmt.Errorf("%q is not a semantic version", original)
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return out, fmt.Errorf("%q is not x.y.z", core)
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || (len(part) > 1 && part[0] == '0') {
			return out, fmt.Errorf("%q is not x.y.z", core)
		}
		out.core[i] = n
	}
	if hasPrerelease {
		out.prerelease = strings.Split(prerelease, ".")
	}
	return out, nil
}

func validVersionIdentifiers(value string, prerelease bool) bool {
	for _, identifier := range strings.Split(value, ".") {
		if identifier == "" {
			return false
		}
		for _, ch := range identifier {
			if (ch < '0' || ch > '9') && (ch < 'A' || ch > 'Z') &&
				(ch < 'a' || ch > 'z') && ch != '-' {
				return false
			}
		}
		if prerelease && isNumericIdentifier(identifier) &&
			len(identifier) > 1 && identifier[0] == '0' {
			return false
		}
	}
	return true
}

func comparePrerelease(a, b []string) int {
	switch {
	case len(a) == 0 && len(b) == 0:
		return 0
	case len(a) == 0:
		return 1
	case len(b) == 0:
		return -1
	}
	for i := 0; i < len(a) && i < len(b); i++ {
		aNumeric, bNumeric := isNumericIdentifier(a[i]), isNumericIdentifier(b[i])
		switch {
		case aNumeric && bNumeric:
			if len(a[i]) < len(b[i]) {
				return -1
			}
			if len(a[i]) > len(b[i]) {
				return 1
			}
			if a[i] < b[i] {
				return -1
			}
			if a[i] > b[i] {
				return 1
			}
		case aNumeric:
			return -1
		case bNumeric:
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			if a[i] > b[i] {
				return 1
			}
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

func isNumericIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	return true
}

func (a *appState) aboutPage() {
	c := ui.Current()
	osName, memory := win.SystemInfo()
	memoryLine := a.tr("Unavailable", "不可用")
	if memory > 0 {
		memoryLine = bytesLine(int64(memory))
	}
	rows := []struct {
		label string
		value string
	}{
		{a.tr("Version", "版本"), version.Line()},
		{a.tr("Built with", "构建环境"), version.BuildLine()},
		{a.tr("Operating system", "操作系统"), osName + " · " + runtime.GOARCH},
		{a.tr("Logical processors", "逻辑处理器"), strconv.Itoa(runtime.NumCPU())},
		{a.tr("Physical memory", "物理内存"), memoryLine},
		{a.tr("Settings file", "设置文件"), a.settingsPath},
	}
	for _, row := range rows {
		ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceMd)).Children(func() {
			ui.Text(row.label).Style(s.Width(150), s.FontSize(textMicro), s.TextColor(colorDim))
			ui.Text(row.value).Style(s.FontSize(textSmall), s.TextColor(colorText))
		})
	}
	ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLineSoft))
	a.extensionBlock()
	ui.Box().Style(s.Width(s.Percent(100)), s.Height(1), s.Background(colorLineSoft))
	view := a.updateSnapshot()
	comparison, comparisonErr := compareVersions(version.BuildVersion, view.latest)
	ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
		label := a.tr("Check for updates", "检查更新")
		if view.busy {
			label = a.tr("Checking…", "检查中…")
		}
		a.secondaryButton("about-update", label, 0, !view.busy, func() {
			a.checkForUpdates()
		})
		switch {
		case view.err != "":
			ui.Text(a.tr("Update check failed: ", "检查更新失败：")+view.err).Style(s.FontSize(textSmall), s.TextColor(colorBad))
		case !view.checked:
			ui.Text(a.tr("Not checked yet.", "还没有检查。")).Style(s.FontSize(textSmall), s.TextColor(colorTextDim))
		case comparisonErr != nil:
			ui.Text(a.tr("The published version could not be compared.", "无法比较已发布版本。")).Style(s.FontSize(textSmall), s.TextColor(colorBad))
		case comparison == 0:
			ui.Text(a.tr("This is the latest release.", "已经是最新版本。")).Style(s.FontSize(textSmall), s.TextColor(colorGood))
		case comparison < 0:
			ui.Text(a.tr("Update available: ", "有可用更新：")+view.latest).Style(s.FontSize(textSmall), s.TextColor(colorText))
		default:
			ui.Text(a.tr("This build is newer than the latest release.", "当前版本高于已发布版本。")).Style(s.FontSize(textSmall), s.TextColor(colorGood))
		}
	})
	if view.url != "" && comparisonErr == nil && comparison < 0 {
		a.secondaryButton("about-open-release", a.tr("Open release page", "打开发布页"), 180, true, func() {
			a.openReleasePage(view.url, c.OpenURLThen)
		})
	}
}

func (a *appState) openReleasePage(address string, fallback func(string, func(error))) {
	opener := a.openURL
	if opener == nil {
		opener = a.contextOpenURL
	}
	if opener == nil {
		opener = fallback
	}
	if opener == nil {
		return
	}
	opener(address, func(err error) {
		if err != nil {
			a.lastErr = safeOpenError(err)
			a.invalidate()
		}
	})
}

func versionsEqual(a, b string) bool {
	n, err := compareVersions(a, b)
	return err == nil && n == 0
}

// extensionBlock is the About page's browser-extension section: the folder the
// release put the extension in, a button that opens it, and the loading steps.
// Loading an unpacked extension is a browser action, so the block shows the
// path and the steps rather than a button that would claim to install it.
func (a *appState) extensionBlock() {
	ui.Text(a.tr("Browser extension", "浏览器扩展")).Style(s.FontSize(textSmall), s.FontWeight(500), s.TextColor(colorText))
	dir, err := a.extensionFolder()
	if err != nil {
		ui.Text(err.Error()).Style(s.FontSize(textSmall), s.TextColor(colorBad))
		ui.Text(a.tr("a release ships the extension beside muxshift.exe; this build has none",
			"正式发布包会把扩展放在 muxshift.exe 旁边；这个构建没有")).
			Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
		return
	}
	ui.Row().Style(s.Width(s.Percent(100)), s.Gap(spaceMd)).Children(func() {
		ui.Text(a.tr("Folder", "目录")).Style(s.Width(150), s.FontSize(textMicro), s.TextColor(colorDim))
		ui.Text(dir).Style(s.FontSize(textSmall), s.TextColor(colorText))
	})
	ui.Row().Style(s.Gap(spaceSm), s.Align(s.Center)).Children(func() {
		ui.Button(a.tr("Open the folder", "打开目录")).Key("about-open-extension").Style(s.Height(30)).OnClick(func() {
			a.report(a.runCommand(command{Kind: commandOpenExtension}))
		})
		ui.Text(a.tr("load it unpacked: edge://extensions or chrome://extensions → developer mode → Load unpacked",
			"加载：edge://extensions 或 chrome://extensions → 开发人员模式 → 加载解压缩的扩展")).
			Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
	})
	ui.Text(a.tr("pair once on Diagnostics; the pairing ends when this window closes",
		"在诊断页配对一次；窗口关闭后失效")).
		Style(s.FontSize(textMicro), s.TextColor(colorTextDim))
}
