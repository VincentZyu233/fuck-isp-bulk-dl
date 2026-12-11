package fibd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/VincentZyu233/fuck-isp-bulk-dl/internal/webui"
)

var levelConsole = map[string]func(tag, msg string){
	"launch":   launch,
	"info":     info,
	"plan":     planLog,
	"download": downloadLog,
	"net":      netLog,
	"stats":    statsLog,
	"ok":       okLog,
	"warn":     warnLog,
	"error":    errorLog,
	"bye":      byeLog,
}

func logByLevel(level, tag, msg string) {
	if fn, ok := levelConsole[level]; ok {
		fn(tag, msg)
		return
	}
	info(tag, msg)
}

type Hub struct {
	mu      sync.Mutex
	clients map[chan Event]struct{}
}

func NewHub() *Hub {
	return &Hub{clients: make(map[chan Event]struct{})}
}

func (h *Hub) subscribe() chan Event {
	ch := make(chan Event, 64)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *Hub) unsubscribe(ch chan Event) {
	h.mu.Lock()
	delete(h.clients, ch)
	h.mu.Unlock()
}

func (h *Hub) broadcast(ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- ev:
		default:
		}
	}
}

// NewSink 组合终端、事件文件与 SSE 广播。
func NewSink(hub *Hub, st *State) Sink {
	return func(level, tag, msg string) {
		logByLevel(level, tag, msg)
		ev := Event{TS: time.Now().Unix(), Level: level, Tag: tag, Msg: msg}
		st.AppendEvent(ev)
		hub.broadcast(ev)
	}
}

type WebServer struct {
	cfg     *Config
	state   *State
	sched   *Scheduler
	hub     *Hub
	ver     string
	started time.Time
	srv     *http.Server
}

func NewWebServer(cfg *Config, st *State, sched *Scheduler, hub *Hub, ver string) *WebServer {
	ws := &WebServer{cfg: cfg, state: st, sched: sched, hub: hub, ver: ver, started: time.Now()}
	mux := http.NewServeMux()
	mux.Handle("/", webui.Handler())
	mux.HandleFunc("/api/status", ws.handleStatus)
	mux.HandleFunc("/api/traffic", ws.handleTraffic)
	mux.HandleFunc("/api/events", ws.handleEvents)
	mux.HandleFunc("/api/events/stream", ws.handleStream)
	mux.HandleFunc("/api/trigger", ws.handleTrigger)
	mux.HandleFunc("/api/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprintln(w, "ok")
	})
	addr := fmt.Sprintf("%s:%d", cfg.Web.Host, cfg.Web.Port)
	ws.srv = &http.Server{
		Addr:              addr,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return ws
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func (ws *WebServer) Addr() string { return ws.srv.Addr }

func (ws *WebServer) URL() string {
	host := ws.cfg.Web.Host
	if host == "0.0.0.0" || host == "::" || host == "" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%d", host, ws.cfg.Web.Port)
}

func (ws *WebServer) ListenAndServe() error { return ws.srv.ListenAndServe() }

func (ws *WebServer) Shutdown(ctx context.Context) error { return ws.srv.Shutdown(ctx) }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type fileView struct {
	Name            string  `json:"name"`
	Mode            string  `json:"mode"`
	SizeGB          float64 `json:"size_gb"`
	RangeGB         float64 `json:"range_gb"`
	Enabled         bool    `json:"enabled"`
	LastUsedTS      int64   `json:"last_used_ts"`
	SuccessCount    int64   `json:"success_count"`
	FailCount       int64   `json:"fail_count"`
	DisabledUntilTS int64   `json:"disabled_until_ts"`
	BytesTotal      int64   `json:"bytes_total"`
}

type statusResponse struct {
	Version  string      `json:"version"`
	Now      int64       `json:"now"`
	UptimeS  int64       `json:"uptime_s"`
	Active   int         `json:"active"`
	Today    *DayUsage   `json:"today"`
	Days     []*DayUsage `json:"days"`
	Files    []fileView  `json:"files"`
	Upcoming []*Slot     `json:"upcoming"`
	Recent   []*Slot     `json:"recent"`
	Config   struct {
		DailyFiles        int     `json:"daily_files"`
		MaxConcurrent     int     `json:"max_concurrent"`
		MaxDailyGB        float64 `json:"max_daily_gb"`
		MaxFileGB         float64 `json:"max_file_gb"`
		SpeedLimitMbps    float64 `json:"speed_limit_mbps"`
		ActiveHours       []int   `json:"active_hours"`
		MinGapMinutes     int     `json:"min_gap_minutes"`
		SlotGraceMinutes  int     `json:"slot_grace_minutes"`
		FileCooldownHours int     `json:"file_cooldown_hours"`
		AllowManual       bool    `json:"allow_manual_trigger"`
		StatePath         string  `json:"state_path"`
		StorageMaxMB      int     `json:"storage_max_disk_mb"`
		StorageMaxAgeDays int     `json:"storage_max_age_days"`
	} `json:"config"`
}

func (ws *WebServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	var resp statusResponse
	resp.Version = ws.ver
	resp.Now = now.Unix()
	resp.UptimeS = int64(now.Sub(ws.started).Seconds())
	resp.Active = ws.sched.ActiveCount()
	resp.Today, resp.Days = ws.state.Usage(14)
	resp.Files = ws.fileViews()
	resp.Upcoming = ws.upcoming(now)
	resp.Recent = ws.state.RecentSlots(30)
	sort.Slice(resp.Recent, func(i, j int) bool { return resp.Recent[i].TS > resp.Recent[j].TS })

	c := &resp.Config
	c.DailyFiles = ws.cfg.Download.DailyFiles
	c.MaxConcurrent = ws.cfg.Download.MaxConcurrent
	c.MaxDailyGB = ws.cfg.Download.MaxDailyGB
	c.MaxFileGB = ws.cfg.Download.MaxFileGB
	c.SpeedLimitMbps = ws.cfg.Download.SpeedLimitMbps
	c.ActiveHours = ws.cfg.Download.ActiveHours
	c.MinGapMinutes = ws.cfg.Download.MinGapMinutes
	c.SlotGraceMinutes = ws.cfg.Download.SlotGraceMinutes
	c.FileCooldownHours = ws.cfg.Download.FileCooldownHours
	c.AllowManual = ws.cfg.Web.AllowManualTrigger
	c.StatePath = ws.cfg.Storage.StatePath
	c.StorageMaxMB = ws.cfg.Storage.MaxDiskMB
	c.StorageMaxAgeDays = ws.cfg.Storage.MaxAgeDays
	writeJSON(w, http.StatusOK, resp)
}

type trafficResponse struct {
	From   int64          `json:"from"`
	To     int64          `json:"to"`
	Bucket string         `json:"bucket"`
	Points []TrafficPoint `json:"points"`
	Total  int64          `json:"total"`
}

func (ws *WebServer) handleTraffic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	now := time.Now()
	from := time.Unix(hourStart(now.Add(-23*time.Hour)), 0)
	to := now
	switch r.URL.Query().Get("range") {
	case "7d":
		from = time.Unix(localDayStart(now.AddDate(0, 0, -6)), 0)
	case "30d":
		from = time.Unix(localDayStart(now.AddDate(0, 0, -29)), 0)
	}
	q := r.URL.Query()
	if v, err := strconv.ParseInt(q.Get("from"), 10, 64); err == nil {
		from = time.Unix(v, 0)
	}
	if v, err := strconv.ParseInt(q.Get("to"), 10, 64); err == nil {
		to = time.Unix(v, 0)
	}
	if to.After(now) {
		to = now
	}
	if !from.Before(to) {
		from = to.Add(-24 * time.Hour)
	}
	if to.Sub(from) > 90*24*time.Hour {
		from = to.Add(-90 * 24 * time.Hour)
	}
	byDay := to.Sub(from) > 48*time.Hour
	points := ws.state.Traffic(from.Unix(), to.Unix(), byDay)
	var total int64
	for _, p := range points {
		total += p.Bytes
	}
	bucket := "hour"
	if byDay {
		bucket = "day"
	}
	writeJSON(w, http.StatusOK, trafficResponse{
		From: from.Unix(), To: to.Unix(), Bucket: bucket, Points: points, Total: total,
	})
}

func (ws *WebServer) fileViews() []fileView {
	states := ws.state.Files()
	out := make([]fileView, 0, len(states))
	for _, f := range states {
		v := fileView{
			Name: f.Name, Enabled: f.Enabled,
			LastUsedTS: f.LastUsedTS, SuccessCount: f.SuccessCount,
			FailCount: f.FailCount, DisabledUntilTS: f.DisabledUntilTS,
			BytesTotal: f.BytesTotal,
		}
		for _, spec := range ws.cfg.Files {
			if spec.Name == f.Name {
				v.Mode = spec.Mode
				v.SizeGB = spec.SizeGB
				v.RangeGB = spec.RangeGB
				break
			}
		}
		out = append(out, v)
	}
	return out
}

func (ws *WebServer) upcoming(now time.Time) []*Slot {
	limit := now.Add(24 * time.Hour).Unix()
	out := make([]*Slot, 0, 16)
	for _, sl := range ws.state.PendingSlots() {
		if sl.TS <= limit {
			out = append(out, sl)
		}
		if len(out) >= 20 {
			break
		}
	}
	return out
}

func (ws *WebServer) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 300
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 5000 {
			limit = n
		}
	}
	events := ws.state.RecentEvents(limit)
	writeJSON(w, http.StatusOK, events)
}

func (ws *WebServer) handleStream(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "stream unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, "retry: 3000\n\n")
	flusher.Flush()

	ch := ws.hub.subscribe()
	defer ws.hub.unsubscribe(ch)
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-ch:
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func (ws *WebServer) handleTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	var body struct {
		Force bool `json:"force"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body)
		if body.Force {
			force = true
		}
	}
	ts, err := ws.sched.Trigger(force)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "slot_ts": ts, "forced": force})
}
