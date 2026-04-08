package crawler

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/playwright-community/playwright-go"
)

type Engine struct {
	NavigationTimeout time.Duration
	SelectorTimeout   time.Duration
	UserAgent         string

	initOnce sync.Once
	initErr  error

	pw      *playwright.Playwright
	browser playwright.Browser
}

func NewEngine(navigationTimeout time.Duration) *Engine {
	if navigationTimeout <= 0 {
		navigationTimeout = 60 * time.Second
	}
	return &Engine{
		NavigationTimeout: navigationTimeout,
		SelectorTimeout:   4 * time.Second,
		UserAgent:         "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36",
	}
}

func (e *Engine) ensureStarted() error {
	e.initOnce.Do(func() {
		if err := playwright.Install(); err != nil {
			e.initErr = fmt.Errorf("install playwright browsers: %w", err)
			return
		}

		pw, err := playwright.Run()
		if err != nil {
			e.initErr = fmt.Errorf("start playwright: %w", err)
			return
		}

		browser, err := pw.Chromium.Launch(playwright.BrowserTypeLaunchOptions{
			Headless: playwright.Bool(true),
			Args: []string{
				"--disable-blink-features=AutomationControlled",
				"--no-sandbox",
				"--disable-dev-shm-usage",
			},
		})
		if err != nil {
			_ = pw.Stop()
			e.initErr = fmt.Errorf("launch browser: %w", err)
			return
		}

		e.pw = pw
		e.browser = browser
	})

	return e.initErr
}

func (e *Engine) Close() error {
	if e.browser != nil {
		if err := e.browser.Close(); err != nil {
			return err
		}
	}
	if e.pw != nil {
		if err := e.pw.Stop(); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) Render(ctx context.Context, targetURL string) (string, string, error) {
	if err := e.ensureStarted(); err != nil {
		return "", "", err
	}

	contextBrowser, err := e.browser.NewContext(playwright.BrowserNewContextOptions{
		UserAgent:      playwright.String(e.UserAgent),
		Locale:         playwright.String("en-US"),
		TimezoneId:     playwright.String("Asia/Jakarta"),
		ServiceWorkers: playwright.ServiceWorkerPolicyBlock,
		Viewport: &playwright.Size{
			Width:  1366,
			Height: 768,
		},
	})
	if err != nil {
		return "", "", fmt.Errorf("new browser context: %w", err)
	}
	defer contextBrowser.Close()

	if err = contextBrowser.AddInitScript(playwright.Script{
		Content: playwright.String(stealthInitScript()),
	}); err != nil {
		return "", "", fmt.Errorf("add stealth init script: %w", err)
	}

	if err = contextBrowser.Route("**/*", func(route playwright.Route) {
		req := route.Request()
		if shouldBlockRequest(req, targetURL) {
			_ = route.Abort()
			return
		}
		_ = route.Continue()
	}); err != nil {
		return "", "", fmt.Errorf("configure route blocking: %w", err)
	}

	page, err := contextBrowser.NewPage()
	if err != nil {
		return "", "", fmt.Errorf("new page: %w", err)
	}

	timeoutMs := float64(e.NavigationTimeout.Milliseconds())
	if _, err = page.Goto(targetURL, playwright.PageGotoOptions{
		WaitUntil: playwright.WaitUntilStateDomcontentloaded,
		Timeout:   &timeoutMs,
	}); err != nil {
		return "", "", fmt.Errorf("goto %s: %w", targetURL, err)
	}

	networkIdleTimeoutMs := float64(minDuration(e.SelectorTimeout, 5*time.Second).Milliseconds())
	_ = page.WaitForLoadState(playwright.PageWaitForLoadStateOptions{
		State:   playwright.LoadStateNetworkidle,
		Timeout: &networkIdleTimeoutMs,
	})

	if err = waitForCriticalSelector(page, e.SelectorTimeout); err != nil {
		return "", "", err
	}

	_, _ = page.Evaluate(`() => document.fonts ? Promise.race([document.fonts.ready, new Promise(r => setTimeout(r, 1200))]) : Promise.resolve()`)
	page.WaitForTimeout(250)

	finalURL := page.URL()

	html, err := page.Content()
	if err != nil {
		return "", "", fmt.Errorf("get page content: %w", err)
	}

	select {
	case <-ctx.Done():
		return "", "", ctx.Err()
	default:
	}

	return finalURL, html, nil
}

func waitForCriticalSelector(page playwright.Page, timeout time.Duration) error {
	selectors := []string{"main", "#__next", "#app", "#root", "body"}
	perSelectorMs := float64(timeout.Milliseconds())
	var lastErr error
	for _, selector := range selectors {
		if _, err := page.WaitForSelector(selector, playwright.PageWaitForSelectorOptions{Timeout: &perSelectorMs}); err == nil {
			return nil
		} else {
			lastErr = err
		}
	}
	if lastErr != nil {
		return fmt.Errorf("wait for critical UI selector: %w", lastErr)
	}
	return nil
}

func shouldBlockRequest(req playwright.Request, targetURL string) bool {
	requestURL := strings.ToLower(req.URL())
	resourceType := strings.ToLower(req.ResourceType())
	targetHost := hostOnly(targetURL)
	requestHost := hostOnly(requestURL)

	trackerPatterns := []string{
		"google-analytics.com",
		"googletagmanager.com",
		"doubleclick.net",
		"facebook.net",
		"connect.facebook.net",
		"analytics",
		"gtm.js",
		"collect?v=",
		"pixel",
	}
	for _, pattern := range trackerPatterns {
		if strings.Contains(requestURL, pattern) {
			return true
		}
	}

	if resourceType == "font" && requestHost != "" && targetHost != "" && requestHost != targetHost {
		return true
	}
	if strings.Contains(requestURL, "fonts.googleapis.com") || strings.Contains(requestURL, "fonts.gstatic.com") {
		return true
	}

	if strings.Contains(requestURL, "/ads") || strings.Contains(requestURL, "adservice") {
		return true
	}

	return false
}

func hostOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func stealthInitScript() string {
	return `
Object.defineProperty(navigator, 'webdriver', { get: () => undefined });
Object.defineProperty(navigator, 'platform', { get: () => 'Win32' });
Object.defineProperty(navigator, 'language', { get: () => 'en-US' });
Object.defineProperty(navigator, 'languages', { get: () => ['en-US', 'en'] });
Object.defineProperty(navigator, 'hardwareConcurrency', { get: () => 8 });
Object.defineProperty(navigator, 'deviceMemory', { get: () => 8 });
Object.defineProperty(navigator, 'plugins', { get: () => [1, 2, 3, 4, 5] });

window.chrome = window.chrome || { runtime: {} };

const originalQuery = window.navigator.permissions && window.navigator.permissions.query;
if (originalQuery) {
	window.navigator.permissions.query = (parameters) => (
		parameters && parameters.name === 'notifications'
			? Promise.resolve({ state: Notification.permission })
			: originalQuery(parameters)
	);
}

const getParameter = WebGLRenderingContext.prototype.getParameter;
WebGLRenderingContext.prototype.getParameter = function(parameter) {
	if (parameter === 37445) return 'Intel Open Source Technology Center';
	if (parameter === 37446) return 'Mesa DRI Intel(R) UHD Graphics 620';
	return getParameter.call(this, parameter);
};
`
}
