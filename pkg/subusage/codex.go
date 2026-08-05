package subusage

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Codex writes a rate_limits event into its session rollout JSONL on every turn.
// We read the newest session file that carries a windowed one — no quota is
// burned, the data is already on disk. Ported from the Rust codex reader:
// windows are classified by DURATION (short <=12h => session; longer => weekly),
// and the main ChatGPT/Codex subscription lane (limit_id empty/"codex") is
// preferred over model-specific sidecars (limit_id "codex_*").

const (
	codexSessionScanLimit      = 256
	codexShortWindowMaxMinutes = 12.0 * 60.0
)

type codexRateWindow struct {
	UsedPercent   float64 `json:"used_percent"`
	WindowMinutes float64 `json:"window_minutes"`
	ResetsAt      *int64  `json:"resets_at"`
}

func (w codexRateWindow) isUsable() bool {
	return isFinite(w.WindowMinutes) && w.WindowMinutes > 0 && isFinite(w.UsedPercent)
}

type codexRateLimits struct {
	LimitID   *string          `json:"limit_id"`
	Primary   *codexRateWindow `json:"primary"`
	Secondary *codexRateWindow `json:"secondary"`
	PlanType  string           `json:"plan_type"`
}

func (r *codexRateLimits) windows() []*codexRateWindow {
	var out []*codexRateWindow
	if r.Primary != nil {
		out = append(out, r.Primary)
	}
	if r.Secondary != nil {
		out = append(out, r.Secondary)
	}
	return out
}

func (r *codexRateLimits) hasWindow() bool {
	for _, w := range r.windows() {
		if w.isUsable() {
			return true
		}
	}
	// hasWindow tracks presence (any window), usability is filtered later.
	return len(r.windows()) > 0
}

func (r *codexRateLimits) isMainSubscriptionLane() bool {
	if r.LimitID == nil || *r.LimitID == "" || *r.LimitID == "codex" {
		return true
	}
	return !strings.HasPrefix(*r.LimitID, "codex_")
}

type codexLine struct {
	Payload    *codexPayload    `json:"payload"`
	RateLimits *codexRateLimits `json:"rate_limits"`
}

type codexPayload struct {
	Type       string           `json:"type"`
	RateLimits *codexRateLimits `json:"rate_limits"`
}

func codexProvider(now time.Time, sessionsDirectory string) ProviderUsage {
	p := unavailable("codex", "Codex", "")
	rl, err := latestCodexRateLimits(sessionsDirectory)
	if err != nil {
		p.Reason = err.Error()
		return p
	}
	markExact(&p, now)
	if rl.PlanType != "" {
		p.Plan = rl.PlanType
	} else {
		p.Plan = "subscription"
	}
	session, weekly := classifyCodexWindows(rl, now)
	p.Session = session
	p.Weekly = weekly
	if p.Session == nil && p.Weekly == nil {
		p.Available = false
		p.Exact = false
		p.State = "unavailable"
		p.UpdatedAt = nil
		p.Reason = "codex rate_limits event had no usable primary/secondary windows"
		return p
	}
	scoreProvider(&p)
	return p
}

// classifyCodexWindows maps windows by duration, not field name (Codex has
// shipped primary=5h+secondary=7d, primary=7d+secondary=null, etc).
func classifyCodexWindows(rl *codexRateLimits, now time.Time) (session, weekly *Window) {
	for _, w := range rl.windows() {
		if !w.isUsable() {
			continue
		}
		projected := codexWindow(w, now)
		if codexIsShortWindow(w.WindowMinutes) {
			if session == nil || projected.WindowSeconds < session.WindowSeconds {
				session = projected
			}
		} else {
			if weekly == nil || projected.WindowSeconds > weekly.WindowSeconds {
				weekly = projected
			}
		}
	}
	return session, weekly
}

func codexIsShortWindow(windowMinutes float64) bool {
	return isFinite(windowMinutes) && windowMinutes > 0 && windowMinutes <= codexShortWindowMaxMinutes
}

func codexWindowLabel(windowMinutes float64) string {
	if !isFinite(windowMinutes) || windowMinutes <= 0 {
		return "window"
	}
	minutes := int64(math.Round(windowMinutes))
	if minutes%(24*60) == 0 {
		return fmt.Sprintf("%dd", minutes/(24*60))
	}
	if minutes%60 == 0 {
		return fmt.Sprintf("%dh", minutes/60)
	}
	if minutes >= 60 {
		return fmt.Sprintf("%.1fh", float64(minutes)/60.0)
	}
	return fmt.Sprintf("%dm", minutes)
}

func codexWindow(w *codexRateWindow, now time.Time) *Window {
	windowSeconds := w.WindowMinutes * 60
	out := &Window{
		Label:         codexWindowLabel(w.WindowMinutes),
		WindowSeconds: windowSeconds,
		UsedPct:       clampPct(w.UsedPercent),
	}
	if w.ResetsAt != nil && *w.ResetsAt > 0 {
		t := time.Unix(*w.ResetsAt, 0).UTC()
		out.ResetsAt = &t
		out.ElapsedPct = elapsedPct(t, windowSeconds, now)
	}
	return out
}

type codexScan struct {
	lastWithWindow     *codexRateLimits
	lastMainWithWindow *codexRateLimits
	windowlessEvents   int
}

// codexRateCache memoizes the newest codex session file that produced the last
// good rate_limits reading, plus its mtime and the sessions dir mtime. codex
// only appends token_count events (advancing the newest file's mtime) and adds
// new rollout files (advancing the dir mtime), so when neither changed the
// on-disk rate_limits is byte-identical and the per-tick full tree walk can be
// skipped — a couple of stat calls instead of thousands.
type codexRateCache struct {
	mu        sync.Mutex
	dir       string
	dirMtime  time.Time
	file      string
	fileMtime time.Time
	result    *codexRateLimits
}

var codexRateCacheEntry codexRateCache

// statMtime returns a path's mtime.
func statMtime(path string) (time.Time, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), nil
}

// store records a successful reading from file under sessionsDir, stat'ing both
// so a later fast path can detect unchanged state. On stat failure it clears the
// cache rather than caching a baseline that could never be invalidated.
func (c *codexRateCache) store(sessionsDir, file string, rl codexRateLimits) {
	dirM, errDir := statMtime(sessionsDir)
	fileM, errFile := statMtime(file)
	if errDir != nil || errFile != nil {
		c.result = nil
		c.file = ""
		c.dir = ""
		return
	}
	stored := rl
	c.dir = sessionsDir
	c.dirMtime = dirM
	c.file = file
	c.fileMtime = fileM
	c.result = &stored
}

func latestCodexRateLimits(sessionsDir string) (*codexRateLimits, error) {
	codexRateCacheEntry.mu.Lock()
	defer codexRateCacheEntry.mu.Unlock()

	// Fast path: if the cached file and the sessions dir are both unchanged
	// since the last successful read, the rate_limits event on disk is byte-
	// identical (codex only appends token_count events and adds new files).
	// Skip the full tree walk and return the cached reading.
	if c := &codexRateCacheEntry; c.result != nil && c.dir == sessionsDir && c.file != "" {
		dirM, errDir := statMtime(sessionsDir)
		fileM, errFile := statMtime(c.file)
		if errDir == nil && errFile == nil && dirM.Equal(c.dirMtime) && fileM.Equal(c.fileMtime) {
			out := *c.result
			return &out, nil
		}
	}

	files, err := codexSessionFiles(sessionsDir)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no codex session files under %s", sessionsDir)
	}
	windowless := 0
	var newestAny *codexRateLimits
	var newestAnyFile string
	for _, f := range files {
		scan := scanRateLimitsInFile(f)
		windowless += scan.windowlessEvents
		if scan.lastMainWithWindow != nil {
			codexRateCacheEntry.store(sessionsDir, f, *scan.lastMainWithWindow)
			return scan.lastMainWithWindow, nil
		}
		if newestAny == nil && scan.lastWithWindow != nil {
			newestAny = scan.lastWithWindow
			newestAnyFile = f
		}
	}
	if newestAny != nil {
		codexRateCacheEntry.store(sessionsDir, newestAnyFile, *newestAny)
		return newestAny, nil
	}
	if windowless > 0 {
		return nil, fmt.Errorf("recent codex sessions contain %d rate_limits event(s) without primary/secondary quota windows", windowless)
	}
	return nil, fmt.Errorf("no rate_limits event found in recent codex sessions")
}

func codexSessionFiles(sessionsDir string) ([]string, error) {
	type fileInfo struct {
		path string
		mod  time.Time
	}
	var found []fileInfo
	err := filepath.WalkDir(sessionsDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() || filepath.Ext(path) != ".jsonl" {
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return nil
		}
		found = append(found, fileInfo{path: path, mod: info.ModTime()})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", sessionsDir, err)
	}
	sort.Slice(found, func(i, j int) bool { return found[i].mod.After(found[j].mod) })
	paths := make([]string, 0, codexSessionScanLimit)
	for i, f := range found {
		if i >= codexSessionScanLimit {
			break
		}
		paths = append(paths, f.path)
	}
	return paths, nil
}

// scanRateLimitsInFile returns the newest windowed rate_limits event (and the
// newest main-lane one) in a codex JSONL file. Lines are oldest→newest so the
// last assignment wins.
func scanRateLimitsInFile(path string) codexScan {
	f, err := os.Open(path)
	if err != nil {
		return codexScan{}
	}
	defer func() { _ = f.Close() }()
	var scan codexScan
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var line codexLine
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			continue
		}
		if line.Payload == nil || line.Payload.Type != "token_count" {
			continue
		}
		rl := line.RateLimits
		if rl == nil {
			rl = line.Payload.RateLimits
		}
		if rl == nil {
			continue
		}
		if rl.hasWindow() {
			if rl.isMainSubscriptionLane() {
				lane := *rl
				scan.lastMainWithWindow = &lane
			}
			any := *rl
			scan.lastWithWindow = &any
		} else {
			scan.windowlessEvents++
		}
	}
	_ = scanner.Err()
	return scan
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
