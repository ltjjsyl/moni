package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ltjjsyl/moni/internal/model"
)

const (
	DefaultMaxTrendPointsPerHost = 2880 // 24h at 30s cadence or ~4h at 5s cadence
	DefaultMaxTaskHistory        = 200
	DefaultMaxAlertEvents        = 300
	DefaultMaxDiagLogs           = 500
	StateFilename                = "state.json"

	PrivacyNoticeZH = "此诊断日志包已自动脱敏：不包含任何明文密码、SSH 私钥、口令、Webhook 密钥、Authorization 头或敏感命令输出。"
	PrivacyNoticeEN = "This diagnostic bundle is automatically redacted: it contains no plaintext passwords, SSH private keys, passphrases, webhook secrets, Authorization headers, or sensitive command outputs."
)

// Ring is a fixed-capacity thread-unsafe circular buffer (guarded by Store mutex).
type Ring[T any] struct {
	items []T
	cap   int
	start int
	count int
}

func NewRing[T any](capacity int) *Ring[T] {
	if capacity <= 0 {
		capacity = 1
	}
	return &Ring[T]{
		items: make([]T, capacity),
		cap:   capacity,
	}
}

func (r *Ring[T]) Push(v T) {
	if r.count < r.cap {
		idx := (r.start + r.count) % r.cap
		r.items[idx] = v
		r.count++
		return
	}
	r.items[r.start] = v
	r.start = (r.start + 1) % r.cap
}

func (r *Ring[T]) Len() int {
	return r.count
}

func (r *Ring[T]) Cap() int {
	return r.cap
}

// Slice returns items in chronological order (oldest -> newest).
func (r *Ring[T]) Slice() []T {
	if r.count == 0 {
		return []T{}
	}
	out := make([]T, r.count)
	for i := 0; i < r.count; i++ {
		out[i] = r.items[(r.start+i)%r.cap]
	}
	return out
}

// Replace overwrites the ring buffer with the last cap elements of items.
func (r *Ring[T]) Replace(items []T) {
	r.start = 0
	r.count = 0
	if len(items) > r.cap {
		items = items[len(items)-r.cap:]
	}
	for _, it := range items {
		r.Push(it)
	}
}

// Store manages bounded in-memory telemetry rings (trends, task history, alert events,
// and redacted diagnostic logs) with atomic 0600 disk flush.
type Store struct {
	mu               sync.RWMutex
	dataDir          string
	statePath        string
	maxTrendPoints   int
	retentionMin     int
	trends           map[string]*Ring[model.TrendPoint]
	taskHistory      *Ring[model.TaskHistoryEntry]
	alertEvents      *Ring[model.AlertEvent]
	diagLogs         *Ring[model.DiagnosticLogEntry]
}

type Options struct {
	DataDir        string
	MaxTrendPoints int
	MaxTaskHistory int
	MaxAlertEvents int
	MaxDiagLogs    int
	RetentionMin   int
}

func New(opts Options) *Store {
	maxTrend := opts.MaxTrendPoints
	if maxTrend <= 0 {
		maxTrend = DefaultMaxTrendPointsPerHost
	}
	maxHist := opts.MaxTaskHistory
	if maxHist <= 0 {
		maxHist = DefaultMaxTaskHistory
	}
	maxAlerts := opts.MaxAlertEvents
	if maxAlerts <= 0 {
		maxAlerts = DefaultMaxAlertEvents
	}
	maxDiag := opts.MaxDiagLogs
	if maxDiag <= 0 {
		maxDiag = DefaultMaxDiagLogs
	}
	retMin := opts.RetentionMin
	if retMin < 30 {
		retMin = 60
	}
	if retMin > 1440 {
		retMin = 1440
	}
	var statePath string
	if opts.DataDir != "" {
		statePath = filepath.Join(opts.DataDir, StateFilename)
	}
	return &Store{
		dataDir:        opts.DataDir,
		statePath:      statePath,
		maxTrendPoints: maxTrend,
		retentionMin:   retMin,
		trends:         make(map[string]*Ring[model.TrendPoint]),
		taskHistory:    NewRing[model.TaskHistoryEntry](maxHist),
		alertEvents:    NewRing[model.AlertEvent](maxAlerts),
		diagLogs:       NewRing[model.DiagnosticLogEntry](maxDiag),
	}
}

func (s *Store) SetRetentionMinutes(min int) {
	if min < 30 {
		min = 30
	}
	if min > 1440 {
		min = 1440
	}
	s.mu.Lock()
	s.retentionMin = min
	s.pruneTrendsLocked(time.Now().UTC())
	s.mu.Unlock()
}

func (s *Store) AddTrendPoint(hostID string, pt model.TrendPoint) {
	if hostID == "" {
		return
	}
	if pt.Timestamp.IsZero() {
		pt.Timestamp = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.trends[hostID]
	if !ok {
		r = NewRing[model.TrendPoint](s.maxTrendPoints)
		s.trends[hostID] = r
	}
	r.Push(pt)
}

func (s *Store) GetTrends(hostID string, window time.Duration) []model.TrendPoint {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.trends[hostID]
	if !ok || r.Len() == 0 {
		return []model.TrendPoint{}
	}
	maxWin := time.Duration(s.retentionMin) * time.Minute
	if window <= 0 || window > maxWin {
		window = maxWin
	}
	cutoff := time.Now().UTC().Add(-window)
	all := r.Slice()
	out := make([]model.TrendPoint, 0, len(all))
	for _, pt := range all {
		if !pt.Timestamp.Before(cutoff) {
			out = append(out, pt)
		}
	}
	return out
}

func (s *Store) DeleteHostTrends(hostID string) {
	s.mu.Lock()
	delete(s.trends, hostID)
	s.mu.Unlock()
}

func (s *Store) pruneTrendsLocked(now time.Time) {
	cutoff := now.Add(-time.Duration(s.retentionMin) * time.Minute)
	for hostID, r := range s.trends {
		all := r.Slice()
		kept := make([]model.TrendPoint, 0, len(all))
		for _, pt := range all {
			if !pt.Timestamp.Before(cutoff) {
				kept = append(kept, pt)
			}
		}
		if len(kept) == 0 {
			delete(s.trends, hostID)
			continue
		}
		r.Replace(kept)
	}
}

// Task history (T5)
func (s *Store) AddTaskHistory(entry model.TaskHistoryEntry) {
	s.mu.Lock()
	s.taskHistory.Push(entry)
	s.mu.Unlock()
}

// GetTaskHistory returns entries newest-first.
func (s *Store) GetTaskHistory(limit int) []model.TaskHistoryEntry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := s.taskHistory.Slice()
	n := len(all)
	if n == 0 {
		return []model.TaskHistoryEntry{}
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]model.TaskHistoryEntry, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, all[i])
	}
	return out
}

// Alert events (A4)
func (s *Store) AddAlertEvent(ev model.AlertEvent) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	s.mu.Lock()
	s.alertEvents.Push(ev)
	s.mu.Unlock()
}

// GetAlertEvents returns events newest-first.
func (s *Store) GetAlertEvents(limit int) []model.AlertEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := s.alertEvents.Slice()
	n := len(all)
	if n == 0 {
		return []model.AlertEvent{}
	}
	if limit <= 0 || limit > n {
		limit = n
	}
	out := make([]model.AlertEvent, 0, limit)
	for i := n - 1; i >= n-limit; i-- {
		out = append(out, all[i])
	}
	return out
}

func (s *Store) UnreadAlertCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	count := 0
	for _, ev := range s.alertEvents.Slice() {
		if !ev.Read && ev.SuppressedReason == model.SuppressNone {
			count++
		}
	}
	return count
}

func (s *Store) MarkAlertsRead(ids []string, all bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	idSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	items := s.alertEvents.Slice()
	marked := 0
	for i := range items {
		if items[i].Read {
			continue
		}
		if all {
			items[i].Read = true
			marked++
		} else if _, ok := idSet[items[i].ID]; ok {
			items[i].Read = true
			marked++
		}
	}
	s.alertEvents.Replace(items)
	return marked
}

// Diagnostic logs with automatic secret redaction (S4).
var (
	rePEMBlock    = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?-----END [A-Z0-9 ]*PRIVATE KEY-----`)
	reBearerToken = regexp.MustCompile(`(?i)(authorization\s*[:=]\s*(?:bearer|basic|token)\s+)[^\s,;"]+`)
	reKVSecret    = regexp.MustCompile(`(?i)\b(password|passwd|passphrase|private_key|webhook_secret|secret|token|api_key)\s*[:=]\s*("[^"]*"|'[^']*'|[^\s,;]+)`)
	reURLCreds    = regexp.MustCompile(`(https?://)([^:@/\s]+):([^@/\s]+)@`)
)

// RedactText strips known secret formats from log messages before storage/export.
func RedactText(input string) string {
	if input == "" {
		return ""
	}
	out := rePEMBlock.ReplaceAllString(input, "[REDACTED_PRIVATE_KEY]")
	out = reBearerToken.ReplaceAllString(out, "${1}[REDACTED]")
	out = reURLCreds.ReplaceAllString(out, "${1}[REDACTED]:[REDACTED]@")
	out = reKVSecret.ReplaceAllString(out, "${1}=[REDACTED]")
	return out
}

func (s *Store) AddDiagLog(level, component, hostID, message string, fields map[string]string) {
	if level == "" {
		level = "info"
	}
	cleanFields := map[string]string(nil)
	if len(fields) > 0 {
		cleanFields = make(map[string]string, len(fields))
		for k, v := range fields {
			lk := strings.ToLower(k)
			if strings.Contains(lk, "pass") || strings.Contains(lk, "secret") ||
				strings.Contains(lk, "key") || strings.Contains(lk, "token") ||
				strings.Contains(lk, "auth") {
				cleanFields[k] = "[REDACTED]"
			} else {
				cleanFields[k] = RedactText(v)
			}
		}
	}
	entry := model.DiagnosticLogEntry{
		Timestamp: time.Now().UTC(),
		Level:     level,
		Component: component,
		HostID:    hostID,
		Message:   RedactText(message),
		Fields:    cleanFields,
	}
	s.mu.Lock()
	s.diagLogs.Push(entry)
	s.mu.Unlock()
}

func (s *Store) BuildDiagnostics(appVersion string) model.DiagnosticBundle {
	s.mu.RLock()
	entries := s.diagLogs.Slice()
	s.mu.RUnlock()
	// Defense-in-depth re-redaction on export
	out := make([]model.DiagnosticLogEntry, len(entries))
	for i, e := range entries {
		e.Message = RedactText(e.Message)
		out[i] = e
	}
	return model.DiagnosticBundle{
		GeneratedAt:     time.Now().UTC(),
		AppVersion:      appVersion,
		Redacted:        true,
		PrivacyNoticeZH: PrivacyNoticeZH,
		PrivacyNoticeEN: PrivacyNoticeEN,
		EntryCount:      len(out),
		Entries:         out,
	}
}

type persistedState struct {
	Version     int                           `json:"version"`
	SavedAt     time.Time                     `json:"saved_at"`
	Trends      map[string][]model.TrendPoint `json:"trends"`
	TaskHistory []model.TaskHistoryEntry      `json:"task_history"`
	AlertEvents []model.AlertEvent            `json:"alert_events"`
}

// Save atomically persists non-secret telemetry rings to <dataDir>/state.json (0600).
func (s *Store) Save() error {
	if s.statePath == "" {
		return nil
	}
	s.mu.Lock()
	s.pruneTrendsLocked(time.Now().UTC())
	trendsMap := make(map[string][]model.TrendPoint, len(s.trends))
	for hostID, r := range s.trends {
		trendsMap[hostID] = r.Slice()
	}
	snap := persistedState{
		Version:     1,
		SavedAt:     time.Now().UTC(),
		Trends:      trendsMap,
		TaskHistory: s.taskHistory.Slice(),
		AlertEvents: s.alertEvents.Slice(),
	}
	s.mu.Unlock()

	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return writeAtomic0600(s.statePath, raw)
}

// Load restores persisted rings from <dataDir>/state.json if it exists.
func (s *Store) Load() error {
	if s.statePath == "" {
		return nil
	}
	raw, err := os.ReadFile(s.statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	var snap persistedState
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for hostID, pts := range snap.Trends {
		r := NewRing[model.TrendPoint](s.maxTrendPoints)
		r.Replace(pts)
		s.trends[hostID] = r
	}
	s.taskHistory.Replace(snap.TaskHistory)
	s.alertEvents.Replace(snap.AlertEvents)
	s.pruneTrendsLocked(time.Now().UTC())
	return nil
}

func writeAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp.*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	renamed = true
	return nil
}
