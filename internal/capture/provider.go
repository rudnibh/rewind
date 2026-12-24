package capture

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/kbinani/screenshot"
)

// ScreenProvider abstracts platform screen capture (Wayland grim, X11, macOS, Windows).
type ScreenProvider interface {
	Name() string
	Grab(ctx context.Context, display int) (image.Image, error)
}

// WindowInfo holds best-effort metadata about the currently focused application window.
type WindowInfo struct {
	AppName     string
	WindowTitle string
}

// WindowInspector inspects the currently focused window for metadata and exclusion rules.
type WindowInspector interface {
	Name() string
	ActiveWindow(ctx context.Context) (WindowInfo, error)
}

// AutoProvider selects the best available capture backend for the current session.
func AutoProvider() ScreenProvider {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if _, err := exec.LookPath("grim"); err == nil {
			return &GrimProvider{}
		}
	}
	return &ScreenshotProvider{}
}

// AutoInspector selects the best available active-window inspector for the current session.
func AutoInspector() WindowInspector {
	if os.Getenv("HYPRLAND_INSTANCE_SIGNATURE") != "" {
		if _, err := exec.LookPath("hyprctl"); err == nil {
			return &HyprlandInspector{}
		}
	}
	if os.Getenv("SWAYSOCK") != "" {
		if _, err := exec.LookPath("swaymsg"); err == nil {
			return &SwayInspector{}
		}
	}
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("osascript"); err == nil {
			return &MacInspector{}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if _, err := exec.LookPath("xprop"); err == nil {
			return &X11Inspector{}
		}
	}
	return &NoopInspector{}
}

// ScreenshotProvider captures screens via kbinani/screenshot (X11/macOS/Windows).
type ScreenshotProvider struct{}

func (p *ScreenshotProvider) Name() string { return "screenshot" }

func (p *ScreenshotProvider) Grab(_ context.Context, display int) (image.Image, error) {
	count := screenshot.NumActiveDisplays()
	if count == 0 {
		return nil, fmt.Errorf("no active displays found")
	}
	if display < 0 || display >= count {
		display = 0
	}
	bounds := screenshot.GetDisplayBounds(display)
	img, err := screenshot.CaptureRect(bounds)
	if err != nil {
		return nil, fmt.Errorf("capture display %d: %w", display, err)
	}
	return img, nil
}

// GrimProvider captures Wayland screens via grim writing PNG directly to stdout.
type GrimProvider struct{}

func (p *GrimProvider) Name() string { return "grim" }

func (p *GrimProvider) Grab(ctx context.Context, _ int) (image.Image, error) {
	grabCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(grabCtx, "grim", "-t", "png", "-")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("grim: %w — %s", err, strings.TrimSpace(stderr.String()))
	}
	img, err := png.Decode(&stdout)
	if err != nil {
		return nil, fmt.Errorf("decode grim png: %w", err)
	}
	return img, nil
}

// HyprlandInspector queries the focused window via hyprctl activewindow -j.
type HyprlandInspector struct{}

func (i *HyprlandInspector) Name() string { return "hyprland" }

func (i *HyprlandInspector) ActiveWindow(ctx context.Context) (WindowInfo, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "hyprctl", "activewindow", "-j").Output()
	if err != nil {
		return WindowInfo{}, err
	}
	var resp struct {
		Class        string `json:"class"`
		InitialClass string `json:"initialClass"`
		Title        string `json:"title"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return WindowInfo{}, err
	}
	app := resp.Class
	if app == "" {
		app = resp.InitialClass
	}
	return WindowInfo{AppName: normalizeAppName(app), WindowTitle: strings.TrimSpace(resp.Title)}, nil
}

// SwayInspector queries the focused window via swaymsg -t get_tree.
type SwayInspector struct{}

func (i *SwayInspector) Name() string { return "sway" }

func (i *SwayInspector) ActiveWindow(ctx context.Context) (WindowInfo, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cmdCtx, "swaymsg", "-t", "get_tree").Output()
	if err != nil {
		return WindowInfo{}, err
	}
	type node struct {
		Focused bool   `json:"focused"`
		Name    string `json:"name"`
		AppID   string `json:"app_id"`
		Nodes   []node `json:"nodes"`
		Float   []node `json:"floating_nodes"`
	}
	var root node
	if err := json.Unmarshal(out, &root); err != nil {
		return WindowInfo{}, err
	}
	var find func(n node) (WindowInfo, bool)
	find = func(n node) (WindowInfo, bool) {
		if n.Focused {
			return WindowInfo{AppName: normalizeAppName(n.AppID), WindowTitle: n.Name}, true
		}
		for _, c := range n.Nodes {
			if info, ok := find(c); ok {
				return info, true
			}
		}
		for _, c := range n.Float {
			if info, ok := find(c); ok {
				return info, true
			}
		}
		return WindowInfo{}, false
	}
	info, _ := find(root)
	return info, nil
}

// X11Inspector queries active window metadata using xprop.
type X11Inspector struct{}

func (i *X11Inspector) Name() string { return "x11" }

func (i *X11Inspector) ActiveWindow(ctx context.Context) (WindowInfo, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	rootOut, err := exec.CommandContext(cmdCtx, "xprop", "-root", "_NET_ACTIVE_WINDOW").Output()
	if err != nil {
		return WindowInfo{}, err
	}
	fields := strings.Fields(string(rootOut))
	if len(fields) == 0 {
		return WindowInfo{}, nil
	}
	winID := fields[len(fields)-1]
	if winID == "0x0" || winID == "" {
		return WindowInfo{}, nil
	}
	propOut, err := exec.CommandContext(cmdCtx, "xprop", "-id", winID, "WM_CLASS", "_NET_WM_NAME").Output()
	if err != nil {
		return WindowInfo{}, err
	}
	var info WindowInfo
	for _, line := range strings.Split(string(propOut), "\n") {
		if strings.HasPrefix(line, "WM_CLASS") {
			parts := strings.Split(line, `"`)
			if len(parts) >= 4 {
				info.AppName = normalizeAppName(parts[3])
			}
		}
		if strings.HasPrefix(line, "_NET_WM_NAME") {
			parts := strings.SplitN(line, `"`, 3)
			if len(parts) >= 2 {
				info.WindowTitle = parts[1]
			}
		}
	}
	return info, nil
}

// MacInspector queries the frontmost app on macOS via osascript.
type MacInspector struct{}

func (i *MacInspector) Name() string { return "macos" }

func (i *MacInspector) ActiveWindow(ctx context.Context) (WindowInfo, error) {
	cmdCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	script := `tell application "System Events" to get name of first application process whose frontmost is true`
	out, err := exec.CommandContext(cmdCtx, "osascript", "-e", script).Output()
	if err != nil {
		return WindowInfo{}, err
	}
	return WindowInfo{AppName: strings.TrimSpace(string(out))}, nil
}

// NoopInspector returns empty window metadata when no platform inspector is available.
type NoopInspector struct{}

func (i *NoopInspector) Name() string { return "none" }

func (i *NoopInspector) ActiveWindow(_ context.Context) (WindowInfo, error) {
	return WindowInfo{}, nil
}

// IsExcluded returns true if the window matches any excluded app or title pattern (case-insensitive substring).
func IsExcluded(info WindowInfo, excludedApps, excludedTitles []string) bool {
	app := strings.ToLower(info.AppName)
	title := strings.ToLower(info.WindowTitle)
	if app != "" {
		for _, p := range excludedApps {
			p = strings.ToLower(strings.TrimSpace(p))
			if p != "" && strings.Contains(app, p) {
				return true
			}
		}
	}
	if title != "" {
		for _, p := range excludedTitles {
			p = strings.ToLower(strings.TrimSpace(p))
			if p != "" && strings.Contains(title, p) {
				return true
			}
		}
	}
	return false
}

func normalizeAppName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Trim reverse-DNS prefixes like "org.mozilla.firefox".
	if idx := strings.LastIndex(s, "."); idx >= 0 && idx < len(s)-1 {
		s = s[idx+1:]
	}
	return s
}
