package crawler

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"log"
	"mime"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"

	"api_crawl/util"
)

var (
	cssURLPattern    = regexp.MustCompile(`url\(\s*['"]?([^'")]+)['"]?\s*\)`)
	cssImportPattern = regexp.MustCompile(`@import\s+(?:url\()?\s*['"]?([^'"\)\s;]+)`) // Handles @import "x.css" and @import url(x.css)
)

type AssetMeta struct {
	ResolvedURL string
	ContentType string
	LocalPath   string
	RelativeRef string
}

type Processor struct {
	Downloader *util.Downloader
	Workers    int
	Options    ProcessOptions
}

type ProcessOptions struct {
	AddBaseTag            bool
	StripInlineEvents     bool
	StripFrameworkScripts bool
	StripAllScripts       bool
	StrictVisual          bool
	ScriptAllowDomains    []string
	ScriptAllowPaths      []string
}

func NewProcessor(d *util.Downloader, workers int) *Processor {
	if workers <= 0 {
		workers = 8
	}
	return &Processor{
		Downloader: d,
		Workers:    workers,
		Options: ProcessOptions{
			StripInlineEvents:     true,
			StripFrameworkScripts: true,
			StripAllScripts:       false,
			StrictVisual:          false,
		},
	}
}

func CleanHTML(htmlContent string) string {
	cleaned, err := CleanHTMLWithOptions(htmlContent, "", false)
	if err != nil {
		return htmlContent
	}
	return cleaned
}

func CleanHTMLWithOptions(htmlContent, originalURL string, addBaseTag bool) (string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(htmlContent))
	if err != nil {
		return "", fmt.Errorf("parse html for clean: %w", err)
	}

	opts := ProcessOptions{
		AddBaseTag:            addBaseTag,
		StripInlineEvents:     true,
		StripFrameworkScripts: true,
		StripAllScripts:       false,
		StrictVisual:          false,
	}
	cleanDocument(doc, originalURL, opts)

	out, err := doc.Html()
	if err != nil {
		return "", fmt.Errorf("serialize cleaned html: %w", err)
	}
	return out, nil
}

func (p *Processor) ProcessAndSave(ctx context.Context, rawHTML, pageURL, outputDir string) error {
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}

	assetsDir := filepath.Join(outputDir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return fmt.Errorf("create assets dir: %w", err)
	}

	doc, err := goquery.NewDocumentFromReader(strings.NewReader(rawHTML))
	if err != nil {
		return fmt.Errorf("parse html: %w", err)
	}

	primaryURLs := p.collectPrimaryResourceURLs(doc, pageURL)
	metas, failed, err := p.downloadAssetsConcurrent(ctx, primaryURLs, assetsDir)
	if err != nil {
		return err
	}

	metas, err = p.processDownloadedCSS(ctx, metas, failed, assetsDir)
	if err != nil {
		return err
	}

	if err := rewriteHTMLDocument(doc, pageURL, metas, failed); err != nil {
		return err
	}

	cleanDocument(doc, pageURL, p.Options)

	html, err := doc.Html()
	if err != nil {
		return fmt.Errorf("serialize html: %w", err)
	}

	indexPath := filepath.Join(outputDir, "index.html")
	content := "<!doctype html>\n" + html
	if err := os.WriteFile(indexPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write index.html: %w", err)
	}

	return nil
}

func (p *Processor) collectPrimaryResourceURLs(doc *goquery.Document, baseURL string) []string {
	set := map[string]struct{}{}

	addURL := func(raw string, resolveBase string) {
		if resolved, ok := resolveAssetURL(resolveBase, raw); ok {
			set[resolved] = struct{}{}
		}
	}

	for _, item := range []struct {
		Selector string
		Attr     string
	}{
		{"img[src]", "src"},
		{"script[src]", "src"},
		{"source[src]", "src"},
		{"video[poster]", "poster"},
		{"image[href]", "href"},
		{"image[xlink\\:href]", "xlink:href"},
		{"use[href]", "href"},
		{"use[xlink\\:href]", "xlink:href"},
	} {
		doc.Find(item.Selector).Each(func(_ int, s *goquery.Selection) {
			if v, ok := s.Attr(item.Attr); ok {
				if item.Selector == "script[src]" && !p.shouldLocalizeScript(v, baseURL) {
					return
				}
				addURL(v, baseURL)
			}
		})
	}

	doc.Find("img[srcset],source[srcset]").Each(func(_ int, s *goquery.Selection) {
		if v, ok := s.Attr("srcset"); ok {
			for _, candidate := range parseSrcsetCandidates(v) {
				addURL(candidate, baseURL)
			}
		}
	})

	doc.Find("link[href]").Each(func(_ int, s *goquery.Selection) {
		href, ok := s.Attr("href")
		if !ok {
			return
		}

		rel, _ := s.Attr("rel")
		rel = strings.ToLower(rel)
		if strings.Contains(rel, "stylesheet") || strings.Contains(rel, "preload") && strings.Contains(strings.ToLower(getAttrOrEmpty(s, "as")), "style") {
			addURL(href, baseURL)
		}
	})

	doc.Find("*[style]").Each(func(_ int, s *goquery.Selection) {
		style, ok := s.Attr("style")
		if !ok {
			return
		}
		for _, raw := range extractCSSURLs(style) {
			addURL(raw, baseURL)
		}
	})

	doc.Find("style").Each(func(_ int, s *goquery.Selection) {
		css := s.Text()
		for _, raw := range extractCSSURLs(css) {
			addURL(raw, baseURL)
		}
	})

	urls := make([]string, 0, len(set))
	for k := range set {
		urls = append(urls, k)
	}
	sort.Strings(urls)
	return urls
}

func (p *Processor) shouldLocalizeScript(rawScriptURL, baseURL string) bool {
	resolved, ok := resolveAssetURL(baseURL, rawScriptURL)
	if !ok {
		return false
	}

	if p.Options.StripAllScripts {
		return false
	}

	if isFrameworkScriptURL(resolved) {
		return false
	}

	if p.Options.StrictVisual {
		baseHost := ""
		if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
			baseHost = strings.ToLower(u.Hostname())
		}
		allowDomains := normalizeRules(p.Options.ScriptAllowDomains)
		allowPaths := normalizeRules(p.Options.ScriptAllowPaths)
		return isWhitelistedScript(resolved, baseHost, allowDomains, allowPaths)
	}

	return true
}

func (p *Processor) downloadAssetsConcurrent(ctx context.Context, urls []string, assetsDir string) (map[string]AssetMeta, map[string]error, error) {
	if len(urls) == 0 {
		return map[string]AssetMeta{}, map[string]error{}, nil
	}

	type result struct {
		url  string
		meta AssetMeta
		err  error
	}

	workerCount := p.Workers
	if workerCount > len(urls) {
		workerCount = len(urls)
	}

	jobs := make(chan string, workerCount*2)
	results := make(chan result, len(urls))

	var wg sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for assetURL := range jobs {
				body, contentType, err := p.Downloader.Download(ctx, assetURL)
				if err != nil {
					results <- result{url: assetURL, err: err}
					continue
				}

				filename := buildAssetFilename(assetURL, contentType)
				localPath := filepath.Join(assetsDir, filename)
				if err := os.WriteFile(localPath, body, 0o644); err != nil {
					results <- result{url: assetURL, err: fmt.Errorf("write asset %s: %w", assetURL, err)}
					continue
				}

				results <- result{url: assetURL, meta: AssetMeta{
					ResolvedURL: assetURL,
					ContentType: contentType,
					LocalPath:   localPath,
					RelativeRef: path.Join("assets", filename),
				}}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for _, u := range urls {
			jobs <- u
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	metas := make(map[string]AssetMeta, len(urls))
	failed := make(map[string]error)
	for res := range results {
		if res.err != nil {
			failed[res.url] = res.err
			continue
		}
		metas[res.meta.ResolvedURL] = res.meta
	}

	if len(failed) > 0 {
		for u, err := range failed {
			log.Printf("asset warning: %s -> %v", u, err)
		}
	}
	return metas, failed, nil
}

func (p *Processor) processDownloadedCSS(ctx context.Context, metas map[string]AssetMeta, failed map[string]error, assetsDir string) (map[string]AssetMeta, error) {
	cssURLs := make([]string, 0)
	for u, meta := range metas {
		if strings.Contains(strings.ToLower(meta.ContentType), "text/css") || strings.HasSuffix(strings.ToLower(meta.LocalPath), ".css") {
			cssURLs = append(cssURLs, u)
		}
	}

	if len(cssURLs) == 0 {
		return metas, nil
	}

	secondarySet := map[string]struct{}{}
	for _, cssURL := range cssURLs {
		cssMeta := metas[cssURL]
		data, err := os.ReadFile(cssMeta.LocalPath)
		if err != nil {
			return nil, fmt.Errorf("read css %s: %w", cssMeta.LocalPath, err)
		}

		for _, raw := range extractCSSURLs(string(data)) {
			if resolved, ok := resolveAssetURL(cssURL, raw); ok {
				if _, exists := metas[resolved]; !exists {
					secondarySet[resolved] = struct{}{}
				}
			}
		}
	}

	if len(secondarySet) > 0 {
		secondaryURLs := make([]string, 0, len(secondarySet))
		for u := range secondarySet {
			secondaryURLs = append(secondaryURLs, u)
		}
		sort.Strings(secondaryURLs)

		downloaded, failedSecondary, err := p.downloadAssetsConcurrent(ctx, secondaryURLs, assetsDir)
		if err != nil {
			return nil, err
		}
		for k, v := range downloaded {
			metas[k] = v
		}
		for k, v := range failedSecondary {
			failed[k] = v
		}
	}

	for _, cssURL := range cssURLs {
		cssMeta := metas[cssURL]
		data, err := os.ReadFile(cssMeta.LocalPath)
		if err != nil {
			return nil, fmt.Errorf("read css for rewrite %s: %w", cssMeta.LocalPath, err)
		}

		rewritten := rewriteCSSURLs(string(data), cssURL, func(resolved string) (string, bool) {
			meta, ok := metas[resolved]
			if ok {
				rel, err := filepath.Rel(filepath.Dir(cssMeta.LocalPath), meta.LocalPath)
				if err != nil {
					return "", false
				}
				return filepath.ToSlash(rel), true
			}
			if _, wasFailed := failed[resolved]; wasFailed {
				return resolved, true
			}
			return "", false
		})

		if err := os.WriteFile(cssMeta.LocalPath, []byte(rewritten), 0o644); err != nil {
			return nil, fmt.Errorf("write rewritten css %s: %w", cssMeta.LocalPath, err)
		}
	}

	return metas, nil
}

func cleanDocument(doc *goquery.Document, originalURL string, opts ProcessOptions) {
	if opts.StripAllScripts {
		doc.Find("script").Remove()
	} else if opts.StrictVisual {
		applyStrictVisualScriptPolicy(doc, originalURL, opts)
	} else if opts.StripFrameworkScripts {
		doc.Find("script").Each(func(_ int, s *goquery.Selection) {
			if shouldRemoveScriptNode(s) {
				s.Remove()
			}
		})
	}

	if opts.StripInlineEvents {
		stripInlineEventHandlers(doc)
	}

	if opts.AddBaseTag && strings.TrimSpace(originalURL) != "" {
		upsertBaseTag(doc, originalURL)
	}
}

func applyStrictVisualScriptPolicy(doc *goquery.Document, originalURL string, opts ProcessOptions) {
	allowDomains := normalizeRules(opts.ScriptAllowDomains)
	allowPaths := normalizeRules(opts.ScriptAllowPaths)

	baseHost := ""
	if u, err := url.Parse(strings.TrimSpace(originalURL)); err == nil {
		baseHost = strings.ToLower(u.Hostname())
	}

	doc.Find("script").Each(func(_ int, s *goquery.Selection) {
		src, hasSrc := s.Attr("src")
		if !hasSrc {
			s.Remove()
			return
		}

		resolved, ok := resolveAssetURL(originalURL, src)
		if !ok {
			s.Remove()
			return
		}

		if isFrameworkScriptURL(resolved) {
			s.Remove()
			return
		}

		if !isWhitelistedScript(resolved, baseHost, allowDomains, allowPaths) {
			s.Remove()
		}
	})
}

func normalizeRules(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		clean := strings.ToLower(strings.TrimSpace(item))
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func isWhitelistedScript(resolvedURL, baseHost string, allowDomains, allowPaths []string) bool {
	u, err := url.Parse(resolvedURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	fullPath := strings.ToLower(u.Path)

	if baseHost != "" && host == baseHost {
		for _, p := range allowPaths {
			if strings.Contains(fullPath, p) {
				return true
			}
		}
	}

	for _, d := range allowDomains {
		if host == d || strings.HasSuffix(host, "."+d) {
			if len(allowPaths) == 0 {
				return true
			}
			for _, p := range allowPaths {
				if strings.Contains(fullPath, p) {
					return true
				}
			}
		}
	}

	return false
}

func isFrameworkScriptURL(raw string) bool {
	lower := strings.ToLower(raw)
	keywords := []string{"webpack", "_next", "chunk", "initial-state", "__next_data__", "nuxt", "hydration", "runtime"}
	for _, k := range keywords {
		if strings.Contains(lower, k) {
			return true
		}
	}
	return false
}

func shouldRemoveScriptNode(s *goquery.Selection) bool {
	if id, ok := s.Attr("id"); ok {
		idLower := strings.ToLower(strings.TrimSpace(id))
		if idLower == "__next_data__" || idLower == "__nuxt" || strings.Contains(idLower, "initial_state") {
			return true
		}
	}

	if src, ok := s.Attr("src"); ok {
		srcLower := strings.ToLower(src)
		keywords := []string{"webpack", "_next", "chunk", "initial-state"}
		for _, k := range keywords {
			if strings.Contains(srcLower, k) {
				return true
			}
		}
	}

	content := strings.ToLower(s.Text())
	inlineKeywords := []string{"window.__initial_state__", "window.__next_data__", "__next_data__", "initial-state"}
	for _, k := range inlineKeywords {
		if strings.Contains(content, k) {
			return true
		}
	}

	return false
}

func stripInlineEventHandlers(doc *goquery.Document) {
	doc.Find("*").Each(func(_ int, s *goquery.Selection) {
		n := s.Get(0)
		if n == nil {
			return
		}

		for _, attr := range n.Attr {
			key := strings.ToLower(strings.TrimSpace(attr.Key))
			if strings.HasPrefix(key, "on") {
				s.RemoveAttr(attr.Key)
			}
		}
	})
}

func upsertBaseTag(doc *goquery.Document, href string) {
	head := doc.Find("head")
	if head.Length() == 0 {
		doc.Find("html").PrependHtml("<head></head>")
		head = doc.Find("head")
	}

	base := head.Find("base")
	if base.Length() > 0 {
		base.SetAttr("href", href)
		return
	}

	head.PrependHtml(`<base href="` + htmlEscapeAttr(href) + `">`)
}

func htmlEscapeAttr(v string) string {
	v = strings.ReplaceAll(v, "&", "&amp;")
	v = strings.ReplaceAll(v, `"`, "&quot;")
	v = strings.ReplaceAll(v, "<", "&lt;")
	v = strings.ReplaceAll(v, ">", "&gt;")
	return v
}

func rewriteHTMLDocument(doc *goquery.Document, baseURL string, metas map[string]AssetMeta, failed map[string]error) error {
	localizer := &assetLocalizer{baseURL: baseURL, metas: metas, failed: failed}

	rewriteAttr := func(selector, attr string, srcset bool) {
		doc.Find(selector).Each(func(_ int, s *goquery.Selection) {
			if srcset {
				v, ok := s.Attr(attr)
				if !ok {
					return
				}
				rewritten := rewriteSrcset(v, baseURL, metas, failed)
				s.SetAttr(attr, rewritten)
				return
			}

			localizer.DownloadAndReplace(attr, s)
		})
	}

	for _, item := range []struct {
		Selector string
		Attr     string
		Srcset   bool
	}{
		{"img[src]", "src", false},
		{"img[srcset]", "srcset", true},
		{"script[src]", "src", false},
		{"source[src]", "src", false},
		{"source[srcset]", "srcset", true},
		{"video[src]", "src", false},
		{"video[poster]", "poster", false},
		{"audio[src]", "src", false},
		{"track[src]", "src", false},
		{"iframe[src]", "src", false},
		{"embed[src]", "src", false},
		{"object[data]", "data", false},
		{"input[src]", "src", false},
		{"image[href]", "href", false},
		{"image[xlink\\:href]", "xlink:href", false},
		{"use[href]", "href", false},
		{"use[xlink\\:href]", "xlink:href", false},
		{"link[href]", "href", false},
	} {
		rewriteAttr(item.Selector, item.Attr, item.Srcset)
	}

	doc.Find("*[style]").Each(func(_ int, s *goquery.Selection) {
		style, ok := s.Attr("style")
		if !ok {
			return
		}
		rewritten := rewriteCSSURLs(style, baseURL, func(resolved string) (string, bool) {
			meta, ok := metas[resolved]
			if ok {
				return meta.RelativeRef, true
			}
			if _, wasFailed := failed[resolved]; wasFailed {
				return resolved, true
			}
			return "", false
		})
		s.SetAttr("style", rewritten)
	})

	doc.Find("style").Each(func(_ int, s *goquery.Selection) {
		css := s.Text()
		rewritten := rewriteCSSURLs(css, baseURL, func(resolved string) (string, bool) {
			meta, ok := metas[resolved]
			if ok {
				return meta.RelativeRef, true
			}
			if _, wasFailed := failed[resolved]; wasFailed {
				return resolved, true
			}
			return "", false
		})
		s.SetText(rewritten)
	})

	return nil
}

func parseSrcsetCandidates(srcset string) []string {
	parts := strings.Split(srcset, ",")
	urls := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		fields := strings.Fields(p)
		if len(fields) == 0 {
			continue
		}
		urls = append(urls, fields[0])
	}
	return urls
}

func rewriteSrcset(srcset, baseURL string, metas map[string]AssetMeta, failed map[string]error) string {
	parts := strings.Split(srcset, ",")
	for i, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		if resolved, ok := resolveAssetURL(baseURL, fields[0]); ok {
			if meta, found := metas[resolved]; found {
				fields[0] = meta.RelativeRef
				parts[i] = strings.Join(fields, " ")
			} else if _, wasFailed := failed[resolved]; wasFailed {
				fields[0] = resolved
				parts[i] = strings.Join(fields, " ")
			}
		}
	}
	return strings.Join(parts, ", ")
}

type assetLocalizer struct {
	baseURL string
	metas   map[string]AssetMeta
	failed  map[string]error
}

func (l *assetLocalizer) DownloadAndReplace(attrName string, selection *goquery.Selection) {
	raw := strings.TrimSpace(getAttrOrEmpty(selection, attrName))
	if raw == "" {
		return
	}

	resolved, ok := resolveAssetURL(l.baseURL, raw)
	if !ok {
		return
	}

	if meta, found := l.metas[resolved]; found {
		selection.SetAttr(attrName, meta.RelativeRef)
		return
	}

	if _, wasFailed := l.failed[resolved]; wasFailed {
		selection.SetAttr(attrName, resolved)
	}
}

func getAttrOrEmpty(selection *goquery.Selection, attrName string) string {
	v, _ := selection.Attr(attrName)
	return v
}

func extractCSSURLs(css string) []string {
	set := map[string]struct{}{}

	for _, m := range cssURLPattern.FindAllStringSubmatch(css, -1) {
		if len(m) > 1 {
			raw := strings.TrimSpace(m[1])
			if raw != "" {
				set[raw] = struct{}{}
			}
		}
	}

	for _, m := range cssImportPattern.FindAllStringSubmatch(css, -1) {
		if len(m) > 1 {
			raw := strings.TrimSpace(m[1])
			if raw != "" {
				set[raw] = struct{}{}
			}
		}
	}

	urls := make([]string, 0, len(set))
	for k := range set {
		urls = append(urls, k)
	}
	return urls
}

func rewriteCSSURLs(css, baseURL string, resolver func(resolved string) (string, bool)) string {
	rewritten := cssURLPattern.ReplaceAllStringFunc(css, func(match string) string {
		subs := cssURLPattern.FindStringSubmatch(match)
		if len(subs) < 2 {
			return match
		}

		raw := strings.TrimSpace(subs[1])
		resolved, ok := resolveAssetURL(baseURL, raw)
		if !ok {
			return match
		}
		replacement, found := resolver(resolved)
		if !found {
			return match
		}

		return `url("` + replacement + `")`
	})

	rewritten = cssImportPattern.ReplaceAllStringFunc(rewritten, func(match string) string {
		subs := cssImportPattern.FindStringSubmatch(match)
		if len(subs) < 2 {
			return match
		}

		raw := strings.TrimSpace(subs[1])
		resolved, ok := resolveAssetURL(baseURL, raw)
		if !ok {
			return match
		}
		replacement, found := resolver(resolved)
		if !found {
			return match
		}

		return strings.Replace(match, raw, replacement, 1)
	})

	return rewritten
}

func resolveAssetURL(baseURL, raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "#") {
		return "", false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "blob:") || strings.HasPrefix(lower, "javascript:") || strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "tel:") {
		return "", false
	}

	base, err := url.Parse(baseURL)
	if err != nil {
		return "", false
	}

	if strings.HasPrefix(raw, "//") {
		return base.Scheme + ":" + raw, true
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}

	if u.IsAbs() {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", false
		}
		return u.String(), true
	}

	resolved := base.ResolveReference(u)
	if resolved.Scheme != "http" && resolved.Scheme != "https" {
		return "", false
	}
	return resolved.String(), true
}

func buildAssetFilename(assetURL, contentType string) string {
	h := sha1.Sum([]byte(assetURL + "|" + time.Now().Format(time.RFC3339Nano)))
	hash := hex.EncodeToString(h[:])[:14]

	ext := fileExtFromURL(assetURL)
	if ext == "" {
		ext = fileExtFromContentType(contentType)
	}
	if ext == "" {
		ext = ".bin"
	}
	return hash + ext
}

func fileExtFromURL(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if len(ext) > 0 && len(ext) <= 8 {
		return ext
	}
	return ""
}

func fileExtFromContentType(contentType string) string {
	if contentType == "" {
		return ""
	}
	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	exts, err := mime.ExtensionsByType(mediaType)
	if err != nil || len(exts) == 0 {
		return ""
	}
	return exts[0]
}
