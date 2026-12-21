package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elda27/vibe-planet/internal/hub"
)

const (
	quotaCacheTTL     = 90 * time.Second
	quotaFetchTimeout = 25 * time.Second
)

type cachedQuotaEntry struct {
	result    hub.ProviderQuotaResult
	fetchedAt time.Time
}

type quotaInFlight struct {
	done chan struct{}
	res  hub.ProviderQuotaResult
}

type providerQuotaCache struct {
	mu       sync.Mutex
	entries  map[string]cachedQuotaEntry
	inflight map[string]*quotaInFlight
}

func newProviderQuotaCache() *providerQuotaCache {
	return &providerQuotaCache{
		entries:  make(map[string]cachedQuotaEntry),
		inflight: make(map[string]*quotaInFlight),
	}
}

func cloneQuotaResult(in hub.ProviderQuotaResult) hub.ProviderQuotaResult {
	out := in
	if len(in.Groups) == 0 {
		out.Groups = []hub.QuotaGroup{}
	} else {
		out.Groups = make([]hub.QuotaGroup, len(in.Groups))
		for i, g := range in.Groups {
			cp := g
			if len(g.Buckets) == 0 {
				cp.Buckets = []hub.QuotaBucket{}
			} else {
				cp.Buckets = append([]hub.QuotaBucket(nil), g.Buckets...)
			}
			out.Groups[i] = cp
		}
	}
	if in.Credits != nil {
		cp := *in.Credits
		out.Credits = &cp
	}
	return out
}

func (c *providerQuotaCache) get(provider string) (hub.ProviderQuotaResult, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ent, ok := c.entries[provider]
	if !ok || time.Since(ent.fetchedAt) > quotaCacheTTL {
		return hub.ProviderQuotaResult{}, false
	}
	res := cloneQuotaResult(ent.result)
	res.Source = "cache"
	return res, true
}

func (c *providerQuotaCache) set(provider string, res hub.ProviderQuotaResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[provider] = cachedQuotaEntry{
		result:    cloneQuotaResult(res),
		fetchedAt: time.Now(),
	}
}

// GetQuota queries live remaining quota for supported providers (agy, codex) with short-TTL caching.
func (d *Daemon) GetQuota(ctx context.Context, p hub.GetQuotaParams) (hub.ProviderQuotaResult, error) {
	provider := hub.NormalizeQuotaProvider(p.Provider)
	if !hub.SupportsQuotaProvider(provider) {
		return hub.ProviderQuotaResult{
			Provider:  provider,
			Supported: false,
			Available: false,
			Source:    "unsupported",
			Groups:    []hub.QuotaGroup{},
		}, nil
	}

	if d.quotaCache != nil && !p.Refresh {
		if cached, ok := d.quotaCache.get(provider); ok {
			return cached, nil
		}
	}

	// Coalesce concurrent non-refresh fetches for the same provider so opening
	// multiple UI components does not spawn duplicate CLI subprocesses.
	var flight *quotaInFlight
	if d.quotaCache != nil && !p.Refresh {
		d.quotaCache.mu.Lock()
		if existing, ok := d.quotaCache.inflight[provider]; ok {
			d.quotaCache.mu.Unlock()
			select {
			case <-existing.done:
				res := cloneQuotaResult(existing.res)
				if res.Available && res.Source == "live" {
					res.Source = "cache"
				}
				return res, nil
			case <-ctx.Done():
				return hub.ProviderQuotaResult{
					Provider:  provider,
					Supported: true,
					Available: false,
					Source:    "error",
					Groups:    []hub.QuotaGroup{},
					Warning:   ctx.Err().Error(),
				}, nil
			}
		}
		flight = &quotaInFlight{done: make(chan struct{})}
		d.quotaCache.inflight[provider] = flight
		d.quotaCache.mu.Unlock()
	}

	finishFlight := func(res hub.ProviderQuotaResult) hub.ProviderQuotaResult {
		if flight != nil && d.quotaCache != nil {
			flight.res = cloneQuotaResult(res)
			d.quotaCache.mu.Lock()
			if d.quotaCache.inflight[provider] == flight {
				delete(d.quotaCache.inflight, provider)
			}
			d.quotaCache.mu.Unlock()
			close(flight.done)
		}
		return res
	}

	fetchCtx, cancel := context.WithTimeout(ctx, quotaFetchTimeout)
	defer cancel()

	var (
		res hub.ProviderQuotaResult
		err error
	)
	switch provider {
	case "agy":
		res, err = fetchAgyQuota(fetchCtx)
	case "codex":
		res, err = fetchCodexQuota(fetchCtx)
	}

	if err != nil {
		return finishFlight(hub.ProviderQuotaResult{
			Provider:  provider,
			Supported: true,
			Available: false,
			Source:    "error",
			Groups:    []hub.QuotaGroup{},
			FetchedAt: time.Now().UTC().Format(time.RFC3339),
			Warning:   compactQuotaError(err),
		}), nil
	}

	res.Provider = provider
	res.Supported = true
	if res.Groups == nil {
		res.Groups = []hub.QuotaGroup{}
	}
	if res.FetchedAt == "" {
		res.FetchedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if res.Source == "" {
		res.Source = "live"
	}
	if res.Available && d.quotaCache != nil {
		d.quotaCache.set(provider, res)
	}
	return finishFlight(res), nil
}

func compactQuotaError(err error) string {
	if err == nil {
		return ""
	}
	msg := stripTerminalNoise(err.Error())
	if len(msg) > 280 {
		msg = msg[:280] + "..."
	}
	return msg
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

func slugifyQuotaID(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func windowMinsFromLabel(window string) int64 {
	switch strings.ToLower(strings.TrimSpace(window)) {
	case "5h", "5-hour", "five-hour", "five_hour":
		return 300
	case "1h", "hourly":
		return 60
	case "24h", "1d", "daily":
		return 1440
	case "weekly", "7d", "week":
		return 10080
	case "monthly", "30d", "month":
		return 43200
	default:
		return 0
	}
}

func formatWindowLabel(mins int64) (code string, displayName string) {
	switch {
	case mins <= 0:
		return "", "Limit"
	case mins == 300:
		return "5h", "5-Hour Limit"
	case mins == 10080:
		return "weekly", "Weekly Limit"
	case mins == 1440:
		return "24h", "Daily Limit"
	case mins%10080 == 0:
		weeks := mins / 10080
		return fmt.Sprintf("%dw", weeks), fmt.Sprintf("%d-Week Limit", weeks)
	case mins%1440 == 0:
		days := mins / 1440
		return fmt.Sprintf("%dd", days), fmt.Sprintf("%d-Day Limit", days)
	case mins%60 == 0:
		hours := mins / 60
		return fmt.Sprintf("%dh", hours), fmt.Sprintf("%d-Hour Limit", hours)
	default:
		return fmt.Sprintf("%dm", mins), fmt.Sprintf("%d-Minute Limit", mins)
	}
}

func sortQuotaBuckets(buckets []hub.QuotaBucket) {
	sort.SliceStable(buckets, func(i, j int) bool {
		mi, mj := buckets[i].WindowMins, buckets[j].WindowMins
		if mi > 0 && mj > 0 && mi != mj {
			return mi < mj
		}
		if (mi > 0) != (mj > 0) {
			return mi > 0
		}
		return false
	})
}

type agyQuotaCommandRunner func(ctx context.Context, args ...string) (stdout string, stderr string, err error)

func isAgyUsageSubcommandUnsupported(errText string) bool {
	lower := strings.ToLower(strings.TrimSpace(errText))
	if lower == "" {
		return false
	}
	return strings.Contains(lower, `unexpected argument "usage"`) ||
		strings.Contains(lower, "unexpected argument 'usage'") ||
		strings.Contains(lower, "unknown command") ||
		strings.Contains(lower, "unknown subcommand") ||
		strings.Contains(lower, "unrecognized subcommand")
}

func runAgyQuotaArgs(ctx context.Context, runner agyQuotaCommandRunner, label string, args ...string) (hub.ProviderQuotaResult, string, error) {
	rawOut, rawErr, runErr := runner(ctx, args...)
	rawOut = strings.TrimSpace(rawOut)
	rawErr = strings.TrimSpace(rawErr)
	if rawOut == "" && runErr != nil {
		if rawErr != "" {
			return hub.ProviderQuotaResult{}, rawErr, fmt.Errorf("%s: %s", label, rawErr)
		}
		return hub.ProviderQuotaResult{}, runErr.Error(), fmt.Errorf("%s: %w", label, runErr)
	}
	res, parseErr := parseAgyQuotaOutput(rawOut)
	if parseErr != nil {
		errDetail := firstNonEmpty(rawErr, rawOut, parseErr.Error())
		if runErr != nil {
			return hub.ProviderQuotaResult{}, errDetail, fmt.Errorf("%s: %s", label, errDetail)
		}
		return hub.ProviderQuotaResult{}, errDetail, parseErr
	}
	return res, "", nil
}

func fetchAgyQuotaWithRunner(ctx context.Context, runner agyQuotaCommandRunner) (hub.ProviderQuotaResult, error) {
	res, detail, err := runAgyQuotaArgs(ctx, runner, "agy usage", "usage", "--json")
	if err == nil {
		return res, nil
	}
	if isAgyUsageSubcommandUnsupported(detail) {
		fallbackRes, _, fallbackErr := runAgyQuotaArgs(ctx, runner, "agy -p /usage", "-p", "/usage", "--output-format", "json")
		if fallbackErr == nil {
			return fallbackRes, nil
		}
		return hub.ProviderQuotaResult{}, fallbackErr
	}
	return hub.ProviderQuotaResult{}, err
}

func fetchAgyQuota(ctx context.Context) (hub.ProviderQuotaResult, error) {
	bin, err := resolveProviderBin("agy")
	if err != nil {
		return hub.ProviderQuotaResult{}, err
	}
	runner := func(runCtx context.Context, args ...string) (string, string, error) {
		cmd := exec.CommandContext(runCtx, bin, args...)
		cmd.Env = SanitizedEnv("")
		hideSubprocessWindow(cmd)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		return stdout.String(), stderr.String(), runErr
	}
	return fetchAgyQuotaWithRunner(ctx, runner)
}

func extractJSONObject(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		return trimmed
	}
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		return trimmed[start : end+1]
	}
	return trimmed
}

func parseAgyQuotaOutput(raw string) (hub.ProviderQuotaResult, error) {
	cleaned := extractJSONObject(raw)
	var doc struct {
		Status   string `json:"status"`
		Error    string `json:"error"`
		Response string `json:"response"`
		Command  *struct {
			Name string `json:"name"`
			Data *struct {
				Description string `json:"description"`
				Groups      []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					Buckets     []struct {
						ID                string   `json:"id"`
						Name              string   `json:"name"`
						Description       string   `json:"description"`
						Window            string   `json:"window"`
						RemainingFraction *float64 `json:"remaining_fraction"`
						ResetTime         string   `json:"reset_time"`
					} `json:"buckets"`
				} `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}

	if err := json.Unmarshal([]byte(cleaned), &doc); err != nil {
		// Fall back to plain-text TSV/table parsing if non-JSON output was produced.
		groups := parseAgyQuotaTextFallback(raw)
		if len(groups) > 0 {
			return hub.ProviderQuotaResult{
				Provider:  "agy",
				Supported: true,
				Available: true,
				Source:    "live",
				Groups:    groups,
			}, nil
		}
		return hub.ProviderQuotaResult{}, fmt.Errorf("parse agy usage json: %w", err)
	}

	if doc.Status != "" && !strings.EqualFold(doc.Status, "SUCCESS") {
		msg := firstNonEmpty(strings.TrimSpace(doc.Error), strings.TrimSpace(doc.Response), "agy usage status="+doc.Status)
		return hub.ProviderQuotaResult{}, errors.New(msg)
	}

	res := hub.ProviderQuotaResult{
		Provider:  "agy",
		Supported: true,
		Source:    "live",
		Groups:    []hub.QuotaGroup{},
	}

	if doc.Command != nil && doc.Command.Data != nil {
		res.Description = strings.TrimSpace(doc.Command.Data.Description)
		for idx, g := range doc.Command.Data.Groups {
			groupName := strings.TrimSpace(g.Name)
			if groupName == "" {
				groupName = fmt.Sprintf("Group %d", idx+1)
			}
			groupID := slugifyQuotaID(groupName)
			if groupID == "" {
				groupID = fmt.Sprintf("group-%d", idx+1)
			}
			buckets := make([]hub.QuotaBucket, 0, len(g.Buckets))
			for bIdx, b := range g.Buckets {
				if b.RemainingFraction == nil {
					continue
				}
				remPct := clampPercent(*b.RemainingFraction * 100.0)
				usedPct := clampPercent(100.0 - remPct)
				win := strings.TrimSpace(b.Window)
				mins := windowMinsFromLabel(win)
				bID := strings.TrimSpace(b.ID)
				if bID == "" {
					bID = fmt.Sprintf("%s-%d", groupID, bIdx)
				}
				bName := strings.TrimSpace(b.Name)
				if bName == "" {
					_, bName = formatWindowLabel(mins)
				}
				buckets = append(buckets, hub.QuotaBucket{
					ID:               bID,
					Name:             bName,
					Window:           win,
					WindowMins:       mins,
					RemainingPercent: remPct,
					UsedPercent:      usedPct,
					ResetAt:          strings.TrimSpace(b.ResetTime),
					Description:      strings.TrimSpace(b.Description),
				})
			}
			sortQuotaBuckets(buckets)
			if len(buckets) > 0 {
				res.Groups = append(res.Groups, hub.QuotaGroup{
					ID:          groupID,
					Name:        groupName,
					Description: strings.TrimSpace(g.Description),
					Buckets:     buckets,
				})
			}
		}
	}

	if len(res.Groups) == 0 && strings.TrimSpace(doc.Response) != "" {
		res.Groups = parseAgyQuotaTextFallback(doc.Response)
	}
	res.Available = len(res.Groups) > 0
	if !res.Available {
		return hub.ProviderQuotaResult{}, errors.New("agy usage returned no quota buckets")
	}
	return res, nil
}

func parseAgyQuotaTextFallback(raw string) []hub.QuotaGroup {
	order := make([]string, 0)
	byGroup := make(map[string]*hub.QuotaGroup)
	for _, rawLine := range strings.Split(raw, "\n") {
		line := stripTerminalNoise(rawLine)
		if line == "" || strings.EqualFold(line, "Quota:") {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 3 {
			continue
		}
		groupName := strings.TrimSpace(parts[0])
		bucketName := strings.TrimSpace(parts[1])
		pctText := strings.TrimSuffix(strings.TrimSpace(parts[2]), "%")
		pct, err := strconv.ParseFloat(pctText, 64)
		if err != nil || groupName == "" {
			continue
		}
		resetAt := ""
		if len(parts) >= 4 {
			resetAt = strings.TrimSpace(parts[3])
		}
		win := ""
		lowerName := strings.ToLower(bucketName)
		switch {
		case strings.Contains(lowerName, "five hour") || strings.Contains(lowerName, "5-hour") || strings.Contains(lowerName, "5h"):
			win = "5h"
		case strings.Contains(lowerName, "week"):
			win = "weekly"
		}
		mins := windowMinsFromLabel(win)
		remPct := clampPercent(pct)
		groupID := slugifyQuotaID(groupName)
		grp, ok := byGroup[groupID]
		if !ok {
			grp = &hub.QuotaGroup{
				ID:      groupID,
				Name:    groupName,
				Buckets: []hub.QuotaBucket{},
			}
			byGroup[groupID] = grp
			order = append(order, groupID)
		}
		grp.Buckets = append(grp.Buckets, hub.QuotaBucket{
			ID:               fmt.Sprintf("%s-%s", groupID, firstNonEmpty(win, strconv.Itoa(len(grp.Buckets)))),
			Name:             bucketName,
			Window:           win,
			WindowMins:       mins,
			RemainingPercent: remPct,
			UsedPercent:      clampPercent(100.0 - remPct),
			ResetAt:          resetAt,
		})
	}
	out := make([]hub.QuotaGroup, 0, len(order))
	for _, id := range order {
		grp := byGroup[id]
		sortQuotaBuckets(grp.Buckets)
		out = append(out, *grp)
	}
	return out
}

func fetchCodexQuota(ctx context.Context) (hub.ProviderQuotaResult, error) {
	bin, err := resolveProviderBin("codex")
	if err != nil {
		return hub.ProviderQuotaResult{}, err
	}
	cmd := exec.CommandContext(ctx, bin, "app-server")
	cmd.Env = SanitizedEnv("")
	hideSubprocessWindow(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return hub.ProviderQuotaResult{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return hub.ProviderQuotaResult{}, err
	}
	cmd.Stderr = io.Discard

	if err := cmd.Start(); err != nil {
		return hub.ProviderQuotaResult{}, err
	}
	res, runErr := fetchCodexQuotaOnIO(ctx, stdout, stdin)
	_ = stdin.Close()
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
	return res, runErr
}

type codexRateLimitWindow struct {
	UsedPercent        float64 `json:"usedPercent"`
	WindowDurationMins *int64  `json:"windowDurationMins"`
	ResetsAt           *int64  `json:"resetsAt"`
}

type codexCreditsSnapshot struct {
	HasCredits bool    `json:"hasCredits"`
	Unlimited  bool    `json:"unlimited"`
	Balance    *string `json:"balance"`
}

type codexRateLimitSnapshot struct {
	LimitID              *string               `json:"limitId"`
	LimitName            *string               `json:"limitName"`
	PlanType             *string               `json:"planType"`
	Primary              *codexRateLimitWindow `json:"primary"`
	Secondary            *codexRateLimitWindow `json:"secondary"`
	Credits              *codexCreditsSnapshot `json:"credits"`
	RateLimitReachedType *string               `json:"rateLimitReachedType"`
}

type codexGetAccountRateLimitsResponse struct {
	OrdinaryUsageAllowed *bool                             `json:"ordinaryUsageAllowed"`
	RateLimits           *codexRateLimitSnapshot           `json:"rateLimits"`
	RateLimitsByLimitID  map[string]codexRateLimitSnapshot `json:"rateLimitsByLimitId"`
}

func formatCodexLimitName(limitID string) string {
	trimmed := strings.TrimSpace(limitID)
	if trimmed == "" || strings.EqualFold(trimmed, "codex") {
		return "Codex"
	}
	parts := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	for i, part := range parts {
		if len(part) > 0 {
			parts[i] = strings.ToUpper(part[:1]) + part[1:]
		}
	}
	return strings.Join(parts, " ")
}

func codexWindowToBucket(groupID, slot string, win *codexRateLimitWindow) (hub.QuotaBucket, bool) {
	if win == nil {
		return hub.QuotaBucket{}, false
	}
	var mins int64
	if win.WindowDurationMins != nil && *win.WindowDurationMins > 0 {
		mins = *win.WindowDurationMins
	}
	code, name := formatWindowLabel(mins)
	if code == "" {
		code = slot
	}
	if name == "Limit" {
		if slot == "primary" {
			name = "Primary Limit"
		} else {
			name = "Secondary Limit"
		}
	}
	usedPct := clampPercent(win.UsedPercent)
	remPct := clampPercent(100.0 - usedPct)
	resetAt := ""
	if win.ResetsAt != nil && *win.ResetsAt > 0 {
		resetAt = time.Unix(*win.ResetsAt, 0).UTC().Format(time.RFC3339)
	}
	return hub.QuotaBucket{
		ID:               fmt.Sprintf("%s:%s", groupID, slot),
		Name:             name,
		Window:           code,
		WindowMins:       mins,
		RemainingPercent: remPct,
		UsedPercent:      usedPct,
		ResetAt:          resetAt,
	}, true
}

func buildCodexQuotaResult(resp codexGetAccountRateLimitsResponse) (hub.ProviderQuotaResult, error) {
	res := hub.ProviderQuotaResult{
		Provider:  "codex",
		Supported: true,
		Source:    "live",
		Groups:    []hub.QuotaGroup{},
	}

	applyMeta := func(snap *codexRateLimitSnapshot) {
		if snap == nil {
			return
		}
		if res.Plan == "" && snap.PlanType != nil {
			res.Plan = strings.TrimSpace(*snap.PlanType)
		}
		if res.Credits == nil && snap.Credits != nil {
			bal := ""
			if snap.Credits.Balance != nil {
				bal = strings.TrimSpace(*snap.Credits.Balance)
			}
			res.Credits = &hub.QuotaCredits{
				HasCredits: snap.Credits.HasCredits,
				Unlimited:  snap.Credits.Unlimited,
				Balance:    bal,
			}
		}
	}

	appendSnapshot := func(fallbackID string, snap codexRateLimitSnapshot) {
		applyMeta(&snap)
		id := strings.TrimSpace(fallbackID)
		if snap.LimitID != nil && strings.TrimSpace(*snap.LimitID) != "" {
			id = strings.TrimSpace(*snap.LimitID)
		}
		if id == "" {
			id = "codex"
		}
		name := formatCodexLimitName(id)
		if snap.LimitName != nil && strings.TrimSpace(*snap.LimitName) != "" {
			name = strings.TrimSpace(*snap.LimitName)
		}
		buckets := make([]hub.QuotaBucket, 0, 2)
		if b, ok := codexWindowToBucket(id, "primary", snap.Primary); ok {
			buckets = append(buckets, b)
		}
		if b, ok := codexWindowToBucket(id, "secondary", snap.Secondary); ok {
			buckets = append(buckets, b)
		}
		sortQuotaBuckets(buckets)
		if len(buckets) > 0 {
			res.Groups = append(res.Groups, hub.QuotaGroup{
				ID:      id,
				Name:    name,
				Buckets: buckets,
			})
		}
	}

	applyMeta(resp.RateLimits)

	if len(resp.RateLimitsByLimitID) > 0 {
		keys := make([]string, 0, len(resp.RateLimitsByLimitID))
		for k := range resp.RateLimitsByLimitID {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i] == "codex" && keys[j] != "codex" {
				return true
			}
			if keys[j] == "codex" && keys[i] != "codex" {
				return false
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys {
			appendSnapshot(k, resp.RateLimitsByLimitID[k])
		}
	} else if resp.RateLimits != nil {
		appendSnapshot("codex", *resp.RateLimits)
	}

	res.Available = len(res.Groups) > 0 || (res.Credits != nil && (res.Credits.HasCredits || res.Credits.Unlimited))
	if !res.Available {
		return hub.ProviderQuotaResult{}, errors.New("codex returned no rate limit windows")
	}
	return res, nil
}

func fetchCodexQuotaOnIO(ctx context.Context, r io.Reader, w io.Writer) (hub.ProviderQuotaResult, error) {
	conn := newJSONRPCConn(r, w, nil, nil)
	if err := conn.Call(ctx, "initialize", map[string]any{
		"clientInfo": map[string]any{
			"name":    "vibe-planet",
			"version": "1.0.0",
		},
	}, nil); err != nil {
		return hub.ProviderQuotaResult{}, fmt.Errorf("codex initialize: %w", err)
	}
	if err := conn.Notify("initialized", map[string]any{}); err != nil {
		return hub.ProviderQuotaResult{}, fmt.Errorf("codex initialized: %w", err)
	}
	var resp codexGetAccountRateLimitsResponse
	if err := conn.Call(ctx, "account/rateLimits/read", nil, &resp); err != nil {
		return hub.ProviderQuotaResult{}, fmt.Errorf("codex account/rateLimits/read: %w", err)
	}
	return buildCodexQuotaResult(resp)
}
