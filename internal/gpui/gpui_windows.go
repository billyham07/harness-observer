//go:build windows

package gpui

import (
	"context"
	"fmt"
	"os"

	"github.com/jchv/go-webview2"
)

// Window sizes at 100% scaling.
const (
	defaultWidth  = 1440
	defaultHeight = 900
	minWidth      = 960
	minHeight     = 640
)

func open(ctx context.Context, opts Options) error {
	if err := os.MkdirAll(DataDir(), 0o755); err != nil {
		return fmt.Errorf("gpui profile dir: %w", err)
	}

	enableDPIAwareness()
	width, height := windowSize(systemDPI())

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     opts.Debug,
		DataPath:  DataDir(),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  "Harness Observer",
			Width:  uint(width),
			Height: uint(height),
			Center: true,
		},
	})
	if w == nil {
		fmt.Fprintln(os.Stderr, "warn: WebView2 is not available; opening the dashboard in a browser")
		return openBrowserAndWait(ctx, opts.URL)
	}

	// Closing the window posts WM_QUIT; Destroy from another thread is how
	// Ctrl+C reaches that path. The extra done channel stops the watcher
	// from calling Destroy after Run has already returned.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			w.Destroy()
		case <-done:
		}
	}()

	placeWindow(w)
	w.Navigate(opts.URL)
	w.Run()
	close(done)
	return nil
}
