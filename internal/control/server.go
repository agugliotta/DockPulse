package control

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dockpulse/dockpulse/internal/auth"
	"github.com/dockpulse/dockpulse/internal/domain"
	"github.com/dockpulse/dockpulse/internal/store"
)

type Server struct {
	store          *store.Store
	bootstrap      string
	client         *http.Client
	log            *slog.Logger
	webDir         string
	cfg            Config
	releaseMu      sync.Mutex
	release        map[string]releaseInfo
	releaseExpires time.Time
	subsMu         sync.Mutex
	subs           map[string]map[chan domain.Event]struct{}
	replay         *auth.ReplayGuard
	batchRunnerMu  sync.Mutex
}

type Config struct {
	Version       string
	TargetVersion string
}

func New(st *store.Store, bootstrap, webDir string, log *slog.Logger, cfg ...Config) *Server {
	c := Config{Version: "dev", TargetVersion: "latest"}
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.TargetVersion == "" {
		c.TargetVersion = "latest"
	}
	return &Server{store: st, bootstrap: bootstrap, client: &http.Client{Timeout: 20 * time.Second}, log: log, webDir: webDir, cfg: c, subs: make(map[string]map[chan domain.Event]struct{}), replay: auth.NewReplayGuard()}
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/v1/health", s.health)
	m.HandleFunc("GET /api/v1/system", s.system)
	m.HandleFunc("POST /api/v1/agents/register", s.register)
	m.HandleFunc("POST /api/v1/agents/heartbeat", s.agentAuthenticated(s.heartbeat))
	m.HandleFunc("POST /api/v1/agent-events", s.agentAuthenticated(s.agentEvent))
	m.HandleFunc("GET /api/v1/agents", s.listAgents)
	m.HandleFunc("GET /api/v1/agents/{id}", s.getAgent)
	m.HandleFunc("DELETE /api/v1/agents/{id}", s.deleteAgent)
	m.HandleFunc("GET /api/v1/agents/{id}/containers", s.agentContainers)
	m.HandleFunc("POST /api/v1/agents/{id}/refresh", s.refresh)
	m.HandleFunc("POST /api/v1/agents/{id}/self-update", s.selfUpdate)
	m.HandleFunc("GET /api/v1/containers", s.listContainers)
	m.HandleFunc("GET /api/v1/containers/{id}", s.getContainer)
	m.HandleFunc("GET /api/v1/containers/{id}/preflight", s.preflight)
	m.HandleFunc("POST /api/v1/containers/{id}/dry-run", s.action("dry-run"))
	m.HandleFunc("POST /api/v1/containers/{id}/update", s.action("update"))
	m.HandleFunc("POST /api/v1/containers/{id}/ignore", s.flag("ignored", true))
	m.HandleFunc("POST /api/v1/containers/{id}/unignore", s.flag("ignored", false))
	m.HandleFunc("POST /api/v1/containers/{id}/protect", s.flag("protected", true))
	m.HandleFunc("POST /api/v1/containers/{id}/unprotect", s.flag("protected", false))
	m.HandleFunc("POST /api/v1/containers/{id}/allow-sensitive", s.flag("sensitive_updates_allowed", true))
	m.HandleFunc("POST /api/v1/containers/{id}/block-sensitive", s.flag("sensitive_updates_allowed", false))
	m.HandleFunc("POST /api/v1/stacks/{agent}/{project}/ignore", s.stackFlag("ignored", true))
	m.HandleFunc("POST /api/v1/stacks/{agent}/{project}/unignore", s.stackFlag("ignored", false))
	m.HandleFunc("POST /api/v1/stacks/{agent}/{project}/protect", s.stackFlag("protected", true))
	m.HandleFunc("POST /api/v1/stacks/{agent}/{project}/unprotect", s.stackFlag("protected", false))
	m.HandleFunc("GET /api/v1/batches", s.listBatches)
	m.HandleFunc("POST /api/v1/batches", s.createBatch)
	m.HandleFunc("GET /api/v1/batches/{id}", s.getBatch)
	m.HandleFunc("POST /api/v1/batches/{id}/stop", s.stopBatch)
	m.HandleFunc("GET /api/v1/jobs", s.listJobs)
	m.HandleFunc("GET /api/v1/jobs/{id}", s.getJob)
	m.HandleFunc("GET /api/v1/jobs/{id}/logs", s.jobLogs)
	m.HandleFunc("GET /api/v1/jobs/{id}/events", s.jobEvents)
	if s.webDir != "" {
		m.HandleFunc("GET /", s.static)
	}
	return s.logging(m)
}

func (s *Server) logging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(auth.HeaderRequest)
		if id == "" {
			id = store.ID("req")
		}
		r.Header.Set(auth.HeaderRequest, id)
		w.Header().Set(auth.HeaderRequest, id)
		start := time.Now()
		next.ServeHTTP(w, r)
		s.log.Info("http_request", "request_id", id, "method", r.Method, "path", r.URL.Path, "duration_ms", time.Since(start).Milliseconds())
	})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func problem(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "status": status})
}
func decode(body io.Reader, v any) error {
	d := json.NewDecoder(io.LimitReader(body, auth.MaxBodyBytes))
	d.DisallowUnknownFields()
	return d.Decode(v)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]string{"status": "ok", "service": "dockpulse-control", "version": s.cfg.Version})
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	agents, err := s.store.Agents(r.Context())
	if err != nil {
		problem(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"version":        s.cfg.Version,
		"target_version": s.cfg.TargetVersion,
		"release":        s.latestRelease(r.Context(), "control"),
		"agent_release":  s.latestRelease(r.Context(), "agent"),
		"protocol":       domain.AgentProtocol,
		"agents":         agents,
	})
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	provided := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if subtle.ConstantTimeCompare([]byte(provided), []byte(s.bootstrap)) != 1 {
		problem(w, 401, "invalid bootstrap token")
		return
	}
	var in struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		BaseURL  string `json:"base_url"`
		Secret   string `json:"secret"`
		Version  string `json:"version"`
		Protocol int    `json:"protocol"`
		ReadOnly bool   `json:"read_only"`
	}
	if err := decode(r.Body, &in); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if in.ID == "" || in.Name == "" || in.Secret == "" || len(in.Secret) < 32 {
		problem(w, 400, "id, name and a secret of at least 32 characters are required")
		return
	}
	if !strings.HasPrefix(in.BaseURL, "http://") && !strings.HasPrefix(in.BaseURL, "https://") {
		problem(w, 400, "base_url must be http(s)")
		return
	}
	a := domain.Agent{Protocol: in.Protocol, ID: in.ID, Name: in.Name, BaseURL: in.BaseURL, Version: in.Version, ReadOnly: in.ReadOnly}
	if err := s.store.RegisterAgent(r.Context(), a, []byte(in.Secret)); err != nil {
		problem(w, 409, err.Error())
		return
	}
	writeJSON(w, 201, map[string]string{"id": in.ID, "status": "registered"})
}

type authHandler func(http.ResponseWriter, *http.Request, []byte)

func (s *Server) agentAuthenticated(next authHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(auth.HeaderAgent)
		secret, err := s.store.AgentSecret(r.Context(), id)
		if err != nil {
			problem(w, 401, "unknown agent")
			return
		}
		body, err := s.replay.Verify(r, secret, time.Now())
		if err != nil {
			problem(w, 401, err.Error())
			return
		}
		next(w, r, body)
	}
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, body []byte) {
	var h domain.Heartbeat
	if err := json.Unmarshal(body, &h); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if h.AgentID != r.Header.Get(auth.HeaderAgent) {
		problem(w, 403, "agent identity mismatch")
		return
	}
	// Freshness is a control-plane observation. Agent clocks can drift or be
	// malicious; never let a client-provided future timestamp keep it healthy.
	receivedAt := time.Now()
	h.SentAt = receivedAt
	if err := s.store.Heartbeat(r.Context(), h); err != nil {
		problem(w, 500, err.Error())
		return
	}
	if h.Inventory != nil {
		h.Inventory.AgentID = h.AgentID
		h.Inventory.SyncedAt = receivedAt
		if err := s.store.UpsertInventory(r.Context(), *h.Inventory); err != nil {
			problem(w, 500, err.Error())
			return
		}
	}
	writeJSON(w, 200, map[string]string{"status": "accepted"})
}

func (s *Server) agentEvent(w http.ResponseWriter, r *http.Request, body []byte) {
	var ev domain.AgentEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if ev.AgentID != r.Header.Get(auth.HeaderAgent) {
		problem(w, 403, "agent identity mismatch")
		return
	}
	job, err := s.store.Job(r.Context(), ev.ControlJobID)
	if err != nil || job.AgentID != ev.AgentID {
		problem(w, 403, "job does not belong to this agent")
		return
	}
	if ev.Message != "" {
		e := domain.Event{JobID: ev.ControlJobID, Level: ev.Level, Message: ev.Message, CreatedAt: time.Now()}
		id, err := s.store.AddEvent(r.Context(), e)
		if err != nil {
			problem(w, 500, err.Error())
			return
		}
		e.ID = id
		s.publish(e)
	}
	if ev.Status != "" {
		if err := s.store.UpdateJob(r.Context(), ev.ControlJobID, ev.Status, ev.Plan, ev.Error); err != nil {
			problem(w, 500, err.Error())
			return
		}
		e := domain.Event{JobID: ev.ControlJobID, Level: "info", Message: "Job status: " + ev.Status, CreatedAt: time.Now()}
		id, err := s.store.AddEvent(r.Context(), e)
		if err != nil {
			problem(w, 500, err.Error())
			return
		}
		e.ID = id
		s.publish(e)
	}
	writeJSON(w, 202, map[string]string{"status": "accepted"})
}

func (s *Server) listAgents(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Agents(r.Context())
	if e != nil {
		problem(w, 500, e.Error())
		return
	}
	if v == nil {
		v = []domain.Agent{}
	}
	writeJSON(w, 200, v)
}
func (s *Server) getAgent(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Agent(r.Context(), r.PathValue("id"))
	if e != nil {
		problem(w, 404, "agent not found")
		return
	}
	writeJSON(w, 200, v)
}
func (s *Server) deleteAgent(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("confirm") != "true" {
		problem(w, 400, "confirm=true is required")
		return
	}
	if e := s.store.DeleteAgent(r.Context(), r.PathValue("id")); e != nil {
		problem(w, 409, e.Error())
		return
	}
	w.WriteHeader(204)
}
func (s *Server) listContainers(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Containers(r.Context(), r.URL.Query().Get("agent_id"))
	if e != nil {
		problem(w, 500, e.Error())
		return
	}
	if v == nil {
		v = []domain.Container{}
	}
	writeJSON(w, 200, v)
}
func (s *Server) agentContainers(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Containers(r.Context(), r.PathValue("id"))
	if e != nil {
		problem(w, 500, e.Error())
		return
	}
	if v == nil {
		v = []domain.Container{}
	}
	writeJSON(w, 200, v)
}
func (s *Server) getContainer(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Container(r.Context(), r.PathValue("id"))
	if e != nil {
		problem(w, 404, "container not found")
		return
	}
	writeJSON(w, 200, v)
}
func (s *Server) flag(flag string, value bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.store.SetContainerFlag(r.Context(), r.PathValue("id"), flag, value); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				problem(w, 404, "container not found")
				return
			}
			problem(w, 500, err.Error())
			return
		}
		c, _ := s.store.Container(r.Context(), r.PathValue("id"))
		if flag == "sensitive_updates_allowed" {
			s.log.Info("sensitive_policy_changed", "container_id", c.ID, "allowed", value, "requested_by", user(r))
		}
		writeJSON(w, 200, c)
	}
}

func (s *Server) stackFlag(flag string, value bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.store.SetStackFlag(r.Context(), r.PathValue("agent"), r.PathValue("project"), flag, value); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				problem(w, 404, "stack not found")
				return
			}
			problem(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"agent_id": r.PathValue("agent"), "project": r.PathValue("project"), flag: value})
	}
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.Agent(r.Context(), r.PathValue("id"))
	if err != nil {
		problem(w, 404, "agent not found")
		return
	}
	var inv domain.Inventory
	if err = s.agentCall(r.Context(), a, "POST", "/refresh", map[string]bool{"check_updates": true}, &inv); err != nil {
		problem(w, 502, err.Error())
		return
	}
	inv.AgentID = a.ID
	if inv.SyncedAt.IsZero() {
		inv.SyncedAt = time.Now()
	}
	if err = s.store.UpsertInventory(r.Context(), inv); err != nil {
		problem(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, inv)
}

func (s *Server) preflight(w http.ResponseWriter, r *http.Request) {
	c, err := s.store.Container(r.Context(), r.PathValue("id"))
	if err != nil {
		problem(w, 404, "container not found")
		return
	}
	a, err := s.store.Agent(r.Context(), c.AgentID)
	if err != nil {
		problem(w, 404, "agent not found")
		return
	}
	scope, err := resolveScope(c, r.URL.Query().Get("scope"))
	if err != nil {
		pf := buildPreflight(c, a, r.URL.Query().Get("scope"))
		writeJSON(w, 200, pf)
		return
	}
	pf := buildPreflight(c, a, scope)
	if c.ManagementKind == "compose" {
		if err := s.validateComposePolicy(r.Context(), c, scope); err != nil {
			pf.CanUpdate = false
			pf.Checks = append(pf.Checks, domain.PreflightCheck{Key: "compose_policy", Label: "Compose scope policies", Status: "block", Message: err.Error()})
		}
	}
	writeJSON(w, 200, pf)
}

func (s *Server) validateComposePolicy(ctx context.Context, selected domain.Container, scope string) error {
	containers, err := s.store.Containers(ctx, selected.AgentID)
	if err != nil {
		return err
	}
	for _, c := range containers {
		if c.ComposeProject == selected.ComposeProject && (scope == "stack" || c.ComposeService == selected.ComposeService) && (c.Ignored || c.Protected || !c.Manageable || (c.Sensitive && !c.AllowsSensitiveUpdates())) {
			return fmt.Errorf("scope includes blocked workload %s; review its management policy", c.Name)
		}
	}
	return nil
}

func resolveScope(c domain.Container, scope string) (string, error) {
	if scope == "" {
		if c.ManagementKind == "compose" {
			scope = "service"
		} else {
			scope = "container"
		}
	}
	if scope != "container" && scope != "service" && scope != "stack" {
		return scope, fmt.Errorf("scope must be container, service, or stack")
	}
	if c.ManagementKind != "compose" && scope != "container" {
		return scope, fmt.Errorf("docker-run targets only support container scope")
	}
	if c.ManagementKind == "compose" && scope == "container" {
		return scope, fmt.Errorf("compose targets support service or stack scope")
	}
	if scope == "stack" && c.ComposeProject == "" {
		return scope, fmt.Errorf("compose project is unavailable")
	}
	return scope, nil
}

func buildPreflight(c domain.Container, a domain.Agent, scope string) domain.UpdatePreflight {
	if scope == "" {
		if c.ManagementKind == "compose" {
			scope = "service"
		} else {
			scope = "container"
		}
	}
	pf := domain.UpdatePreflight{ContainerID: c.ID, AgentID: c.AgentID, Scope: scope, CanDryRun: true, CanUpdate: true}
	add := func(key, label, status, message string) {
		pf.Checks = append(pf.Checks, domain.PreflightCheck{Key: key, Label: label, Status: status, Message: message})
		if status == "block" {
			pf.CanUpdate = false
		}
	}
	addDryRunBlock := func(key, label, message string) {
		pf.Checks = append(pf.Checks, domain.PreflightCheck{Key: key, Label: label, Status: "block", Message: message})
		pf.CanDryRun = false
		pf.CanUpdate = false
	}
	compatibility := domain.AgentCompatibility(a.Protocol, a.Version)
	if compatibility.Status == "incompatible" {
		addDryRunBlock("compatibility", "Server compatibility", compatibility.Reason)
	} else if compatibility.Status == "unknown" {
		add("compatibility", "Server compatibility", "warn", compatibility.Reason)
	} else {
		add("compatibility", "Server compatibility", "pass", compatibility.Reason)
	}
	if _, err := resolveScope(c, scope); err != nil {
		addDryRunBlock("scope", "Update scope", err.Error())
	} else {
		add("scope", "Update scope", "pass", "Scope "+scope+" is valid for this "+c.ManagementKind+" workload.")
	}
	switch a.Status {
	case "offline":
		addDryRunBlock("agent_status", "Agent connectivity", "Agent is offline; DockPulse cannot dispatch dry-run or update requests.")
	case "degraded":
		add("agent_status", "Agent connectivity", "warn", "Agent heartbeat is degraded; refresh inventory before updating.")
	default:
		add("agent_status", "Agent connectivity", "pass", "Agent is online and reachable from the control plane.")
	}
	if a.ReadOnly {
		add("agent_mode", "Agent mode", "block", "Agent is read-only. Dry-run may work, but updates are blocked until DOCKPULSE_READ_ONLY=false.")
	} else {
		add("agent_mode", "Agent mode", "pass", "Agent is writable for confirmed updates.")
	}
	if !c.Manageable {
		addDryRunBlock("manageability", "Workload contract", "Target is not safely manageable: "+c.SafetyReason)
	} else {
		add("manageability", "Workload contract", "pass", "DockPulse has enough metadata to inspect and update this workload.")
	}
	if c.Ignored {
		add("ignored", "Ignored policy", "block", "Target is ignored. Unignore it before updating.")
	} else {
		add("ignored", "Ignored policy", "pass", "Target is not ignored.")
	}
	if c.Protected {
		add("protected", "Protected policy", "block", "Target is protected. Unprotect it before updating.")
	} else {
		add("protected", "Protected policy", "pass", "Target is not protected.")
	}
	if c.Sensitive && !c.AllowsSensitiveUpdates() {
		addDryRunBlock("sensitive", "Sensitive workload", "Updates for this data service are blocked. Enable them in Management policy.")
	} else if c.Sensitive {
		add("sensitive", "Sensitive workload", "warn", "Sensitive workload is explicitly allowed; confirm application backup and recovery posture.")
	} else {
		add("sensitive", "Sensitive workload", "pass", "No sensitive workload policy is blocking this target.")
	}
	if c.ManagementKind == "compose" {
		if c.ComposeWorkingDir == "" {
			addDryRunBlock("compose_dir", "Compose directory", "Compose working directory is missing from Docker metadata.")
		} else {
			add("compose_dir", "Compose directory", "pass", "Compose project directory is known: "+c.ComposeWorkingDir)
		}
	}
	if c.UpdateAvailable {
		add("image_digest", "Image freshness", "pass", "Registry digest differs from the local image digest.")
	} else if c.RemoteDigest == "" || c.CurrentDigest == "" {
		add("image_digest", "Image freshness", "warn", "Digest comparison is incomplete; refresh inventory before deciding.")
	} else {
		add("image_digest", "Image freshness", "warn", "No digest change is currently detected.")
	}
	return pf
}

func (s *Server) selfUpdate(w http.ResponseWriter, r *http.Request) {
	a, err := s.store.Agent(r.Context(), r.PathValue("id"))
	if err != nil {
		problem(w, 404, "agent not found")
		return
	}
	if a.Status == "offline" {
		problem(w, 409, "agent is offline")
		return
	}
	if a.ReadOnly {
		problem(w, 409, "agent is read-only")
		return
	}
	var in struct {
		Confirm       bool   `json:"confirm"`
		TargetVersion string `json:"target_version"`
	}
	if err := decode(r.Body, &in); err != nil && !errors.Is(err, io.EOF) {
		problem(w, 400, err.Error())
		return
	}
	if !in.Confirm {
		problem(w, 400, "explicit confirmation is required")
		return
	}
	if in.TargetVersion == "" {
		in.TargetVersion = s.cfg.TargetVersion
	}
	if in.TargetVersion == "latest" {
		release := s.latestRelease(r.Context(), "agent")
		if release.Version == "" {
			problem(w, 503, "Latest agent version is unknown; retry or choose an explicit version")
			return
		}
		in.TargetVersion = release.Version
	}
	if !stableReleaseTag.MatchString(in.TargetVersion) {
		problem(w, 400, "target_version must be a stable agent version X.Y.Z")
		return
	}
	j := domain.Job{ID: store.ID("job"), AgentID: a.ID, TargetKey: a.ID + ":self-update", Action: "self-update", Status: domain.StatusQueued, RequestedBy: user(r), CorrelationID: r.Header.Get(auth.HeaderRequest), CreatedAt: time.Now()}
	if err = s.store.CreateJob(r.Context(), j); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			problem(w, 409, "an update is already active for this target")
			return
		}
		problem(w, 500, err.Error())
		return
	}
	var out domain.ActionResponse
	err = s.agentCall(r.Context(), a, "POST", "/self-update", domain.SelfUpdateRequest{ControlJobID: j.ID, TargetVersion: in.TargetVersion, Confirm: in.Confirm}, &out)
	if err != nil {
		s.dispatchProblem(w, j.ID, err)
		return
	}
	if err = s.store.SetAgentJob(r.Context(), j.ID, out.JobID); err != nil {
		problem(w, 500, "could not persist agent job: "+err.Error())
		return
	}
	j, _ = s.store.Job(r.Context(), j.ID)
	writeJSON(w, 202, j)
}

type workloadAction struct {
	Confirm bool   `json:"confirm"`
	Scope   string `json:"scope"`
}

func (s *Server) action(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in workloadAction
		if err := decode(r.Body, &in); err != nil && !errors.Is(err, io.EOF) {
			problem(w, 400, err.Error())
			return
		}
		j, status, err := s.performAction(r.Context(), r.PathValue("id"), kind, in, store.ID("job"), user(r), r.Header.Get(auth.HeaderRequest))
		if err != nil {
			problem(w, status, err.Error())
			return
		}
		writeJSON(w, status, j)
	}
}

func (s *Server) performAction(ctx context.Context, containerID, kind string, in workloadAction, jobID, requestedBy, correlationID string) (domain.Job, int, error) {
	c, err := s.store.Container(ctx, containerID)
	if err != nil {
		return domain.Job{}, 404, errors.New("container not found")
	}
	a, err := s.store.Agent(ctx, c.AgentID)
	if err != nil {
		return domain.Job{}, 404, errors.New("agent not found")
	}
	if a.Compatibility.Status == "incompatible" {
		return domain.Job{}, 409, errors.New(a.Compatibility.Reason)
	}
	in.Scope, err = resolveScope(c, in.Scope)
	if err != nil {
		return domain.Job{}, 400, err
	}
	if kind == "update" && !in.Confirm {
		return domain.Job{}, 400, errors.New("explicit confirmation is required")
	}
	if kind == "update" && a.ReadOnly {
		return domain.Job{}, 409, errors.New("agent is read-only")
	}
	if c.Sensitive && !c.AllowsSensitiveUpdates() {
		return domain.Job{}, 409, errors.New("sensitive workload updates are blocked; enable them in Management policy")
	}
	if kind == "update" && (c.Ignored || c.Protected) {
		return domain.Job{}, 409, errors.New("target is ignored, protected, or sensitive; change its policy before updating")
	}
	if kind == "update" && !c.Manageable {
		return domain.Job{}, 409, errors.New("target is not safely manageable: " + c.SafetyReason)
	}
	if a.Status == "offline" {
		return domain.Job{}, 409, errors.New("agent is offline")
	}
	if kind == "update" && c.ManagementKind == "compose" {
		if err := s.validateComposePolicy(ctx, c, in.Scope); err != nil {
			return domain.Job{}, 409, err
		}
	}
	policy := map[string]bool{}
	if c.SensitiveUpdatesAllowed != nil {
		key := c.DockerID
		if c.ManagementKind == "compose" {
			key = c.ComposeService
		}
		policy[key] = c.AllowsSensitiveUpdates()
	}
	if in.Scope == "stack" {
		members, err := s.store.Containers(ctx, c.AgentID)
		if err != nil {
			return domain.Job{}, 500, err
		}
		for _, member := range members {
			if member.ComposeProject == c.ComposeProject && member.SensitiveUpdatesAllowed != nil {
				policy[member.ComposeService] = member.AllowsSensitiveUpdates()
			}
		}
	}
	target := c.ID
	if c.ManagementKind == "compose" && c.ComposeProject != "" {
		target = c.AgentID + ":stack:" + c.ComposeProject
	}
	j := domain.Job{ID: jobID, AgentID: c.AgentID, ContainerID: c.ID, TargetKey: target, Action: kind, Status: domain.StatusQueued, RequestedBy: requestedBy, CorrelationID: correlationID, CreatedAt: time.Now()}
	if err = s.store.CreateJob(ctx, j); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return domain.Job{}, 409, errors.New("an update is already active for this target")
		}
		return domain.Job{}, 500, err
	}
	path := "/dry-run"
	if kind == "update" {
		path = "/update"
	}
	var out domain.ActionResponse
	err = s.agentCall(ctx, a, "POST", path, domain.ActionRequest{ControlJobID: j.ID, ContainerID: c.DockerID, Scope: in.Scope, Confirm: in.Confirm, SensitivePolicy: policy}, &out)
	if err != nil {
		s.dispatchFailed(j.ID, err)
		return j, dispatchStatus(err), err
	}
	if err = s.store.SetAgentJob(ctx, j.ID, out.JobID); err != nil {
		return domain.Job{}, 500, errors.New("could not persist agent job: " + err.Error())
	}
	if out.Plan != "" {
		_ = s.store.UpdateJob(ctx, j.ID, domain.StatusSucceeded, out.Plan, "")
	}
	j, err = s.store.Job(ctx, j.ID)
	if err != nil {
		return j, 500, err
	}
	return j, http.StatusAccepted, nil
}

type agentRejection struct {
	status  int
	message string
}

func (e *agentRejection) Error() string {
	message := e.message
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal([]byte(message), &body) == nil && body.Error != "" {
		message = body.Error
	}
	return fmt.Sprintf("agent rejected request (%d): %s", e.status, message)
}

// Preserve explicit rejections so clients can distinguish them from uncertain dispatches.
func (s *Server) dispatchProblem(w http.ResponseWriter, id string, cause error) {
	s.dispatchFailed(id, cause)
	problem(w, dispatchStatus(cause), cause.Error())
}

func dispatchStatus(cause error) int {
	status := http.StatusBadGateway
	var rejection *agentRejection
	if errors.As(cause, &rejection) && rejection.status >= 400 && rejection.status < 500 {
		status = rejection.status
	}
	return status
}

func (s *Server) dispatchFailed(id string, cause error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	job, err := s.store.Job(ctx, id)
	if err != nil {
		s.log.Error("dispatch_job_lookup_failed", "job_id", id, "error", err)
		return
	}
	if job.Status == domain.StatusSucceeded || job.Status == domain.StatusFailed {
		return
	}
	var rejection *agentRejection
	if job.Action == "dry-run" || (errors.As(cause, &rejection) && rejection.status >= 400 && rejection.status < 500) {
		if err := s.store.UpdateJob(ctx, id, domain.StatusFailed, "", cause.Error()); err != nil {
			s.log.Error("dispatch_status_failed", "job_id", id, "error", err)
		}
		return
	}
	// A lost or malformed acceptance response does not prove that Docker stayed unchanged.
	message := "Dispatch acceptance is unknown; execution lock retained. Verify agent and Docker state before reconciliation: " + cause.Error()
	if _, err := s.store.AddEvent(ctx, domain.Event{JobID: id, Level: "warn", Message: message, CreatedAt: time.Now()}); err != nil {
		s.log.Error("dispatch_audit_failed", "job_id", id, "error", err)
	}
	s.log.Warn("dispatch_unknown", "job_id", id, "error", cause)
}

func user(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("X-DockPulse-User"))
	if v == "" {
		return "local-admin"
	}
	return v
}
func (s *Server) agentCall(ctx context.Context, a domain.Agent, method, path string, input, output any) error {
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, a.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	secret, err := s.store.AgentSecret(ctx, a.ID)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(auth.HeaderRequest, store.ID("req"))
	auth.Sign(req, a.ID, secret, body, time.Now())
	client := *s.client
	if path == "/refresh" {
		client.Timeout = 100 * time.Second
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("agent %s unreachable: %w", a.Name, err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, auth.MaxBodyBytes))
	if res.StatusCode >= 300 {
		return &agentRejection{res.StatusCode, strings.TrimSpace(string(b))}
	}
	if output != nil {
		if err := json.Unmarshal(b, output); err != nil {
			return err
		}
		if response, ok := output.(*domain.ActionResponse); ok && response.JobID == "" {
			return fmt.Errorf("agent response omitted job_id")
		}
	}
	return nil
}

func (s *Server) listJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	v, e := s.store.Jobs(r.Context(), limit)
	if e != nil {
		problem(w, 500, e.Error())
		return
	}
	if v == nil {
		v = []domain.Job{}
	}
	writeJSON(w, 200, v)
}
func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Job(r.Context(), r.PathValue("id"))
	if e != nil {
		problem(w, 404, "job not found")
		return
	}
	writeJSON(w, 200, v)
}
func (s *Server) jobLogs(w http.ResponseWriter, r *http.Request) {
	v, e := s.store.Events(r.Context(), r.PathValue("id"), 0)
	if e != nil {
		problem(w, 500, e.Error())
		return
	}
	if v == nil {
		v = []domain.Event{}
	}
	writeJSON(w, 200, v)
}
func (s *Server) jobEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		problem(w, 500, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := make(chan domain.Event, 16)
	s.subscribe(r.PathValue("id"), ch)
	defer s.unsubscribe(r.PathValue("id"), ch)
	after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	existing, _ := s.store.Events(r.Context(), r.PathValue("id"), after)
	for _, e := range existing {
		writeSSE(w, e)
		flusher.Flush()
	}
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case e := <-ch:
			writeSSE(w, e)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}
func writeSSE(w io.Writer, e domain.Event) {
	b, _ := json.Marshal(e)
	fmt.Fprintf(w, "id: %d\nevent: log\ndata: %s\n\n", e.ID, b)
}
func (s *Server) subscribe(id string, ch chan domain.Event) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	if s.subs[id] == nil {
		s.subs[id] = make(map[chan domain.Event]struct{})
	}
	s.subs[id][ch] = struct{}{}
}
func (s *Server) unsubscribe(id string, ch chan domain.Event) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	delete(s.subs[id], ch)
	close(ch)
}
func (s *Server) publish(e domain.Event) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	for ch := range s.subs[e.JobID] {
		select {
		case ch <- e:
		default:
		}
	}
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		problem(w, 404, "not found")
		return
	}
	p := filepath.Join(s.webDir, filepath.Clean(r.URL.Path))
	if info, err := os.Stat(p); err == nil && !info.IsDir() {
		http.ServeFile(w, r, p)
		return
	}
	index := filepath.Join(s.webDir, "index.html")
	if _, err := os.Stat(index); errors.Is(err, os.ErrNotExist) {
		problem(w, 404, "web application not built")
		return
	}
	http.ServeFile(w, r, index)
}
