package control

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/dockpulse/dockpulse/internal/domain"
	"github.com/dockpulse/dockpulse/internal/store"
)

func (s *Server) listBatches(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.Batches(r.Context())
	if err != nil {
		problem(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, b)
}
func (s *Server) getBatch(w http.ResponseWriter, r *http.Request) {
	b, err := s.store.Batch(r.Context(), r.PathValue("id"))
	if err != nil {
		problem(w, 404, "batch not found")
		return
	}
	writeJSON(w, 200, b)
}
func (s *Server) stopBatch(w http.ResponseWriter, r *http.Request) {
	if err := s.store.StopBatch(r.Context(), r.PathValue("id")); err != nil {
		problem(w, 500, err.Error())
		return
	}
	s.getBatch(w, r)
}
func (s *Server) createBatch(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm   bool     `json:"confirm"`
		RequestID string   `json:"request_id"`
		IDs       []string `json:"container_ids"`
	}
	if err := decode(r.Body, &in); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if !in.Confirm || len(in.RequestID) < 8 || len(in.RequestID) > 100 || len(in.IDs) == 0 || len(in.IDs) > 500 {
		problem(w, 400, "confirmation, request_id and 1–500 targets are required")
		return
	}
	if b, err := s.store.BatchByRequest(r.Context(), in.RequestID); err == nil {
		if len(b.Entries) != len(in.IDs) {
			problem(w, 409, "request_id already used for another selection")
			return
		}
		for i, id := range in.IDs {
			if b.Entries[i].ContainerID != id {
				problem(w, 409, "request_id already used for another selection")
				return
			}
		}
		writeJSON(w, 200, b)
		return
	} else if !errors.Is(err, sql.ErrNoRows) {
		problem(w, 500, err.Error())
		return
	}
	b := domain.Batch{ID: store.ID("batch"), RequestID: in.RequestID, Status: "running", RequestedBy: user(r), CreatedAt: time.Now(), Entries: []domain.BatchEntry{}}
	seen := map[string]bool{}
	for _, id := range in.IDs {
		c, err := s.store.Container(r.Context(), id)
		if err != nil {
			problem(w, 404, "selected container not found")
			return
		}
		scope, _ := resolveScope(c, "")
		e := domain.BatchEntry{ContainerID: c.ID, Name: c.Name, AgentID: c.AgentID, Scope: scope, Status: "pending"}
		key := c.ID
		if c.ManagementKind == "compose" {
			key = fmt.Sprintf("%q/%q/%q", c.AgentID, c.ComposeProject, c.ComposeService)
		}
		if seen[key] {
			e.Status = "excluded"
			e.Message = "Included through another replica of this Compose service."
		}
		seen[key] = true
		b.Entries = append(b.Entries, e)
	}
	if err := s.store.CreateBatch(r.Context(), b); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			// A retry can race its original request; never create a second queue.
			if existing, e := s.store.BatchByRequest(r.Context(), in.RequestID); e == nil {
				if len(existing.Entries) != len(in.IDs) {
					problem(w, 409, "request_id already used for another selection")
					return
				}
				for i, id := range in.IDs {
					if existing.Entries[i].ContainerID != id {
						problem(w, 409, "request_id already used for another selection")
						return
					}
				}
				writeJSON(w, 200, existing)
				return
			}
			problem(w, 409, "another batch is active; open its progress before starting a new batch")
			return
		}
		problem(w, 500, err.Error())
		return
	}
	writeJSON(w, 202, b)
}

// RunBatches has a single dispatcher. Every dispatch is recorded before contacting an agent.
func (s *Server) RunBatches(ctx context.Context) {
	s.batchRunnerMu.Lock()
	defer s.batchRunnerMu.Unlock()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if err := s.advanceBatch(ctx); err != nil && ctx.Err() == nil {
			s.log.Error("batch_runner", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) advanceBatch(ctx context.Context) error {
	b, err := s.store.ActiveBatch(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	paused := map[string]bool{}
	for _, e := range b.Entries {
		if e.Status == "unknown" || e.Status == "paused" {
			paused[e.AgentID] = true
		}
	}
	for i := range b.Entries {
		e := &b.Entries[i]
		if e.Status == "dispatching" || e.Status == "running" {
			// On restart, observe the preallocated job ID. Never resend a dispatch with uncertain acceptance.
			j, err := s.store.Job(ctx, e.JobID)
			if err != nil {
				if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				e.Status = "unknown"
				e.JobID = ""
				e.Message = "Dispatch was interrupted before its result was saved. Check agent and Jobs before retrying."
			} else if j.Status == domain.StatusSucceeded || j.Status == domain.StatusFailed {
				e.Status = j.Status
				e.Message = j.Error
				if e.Status == domain.StatusSucceeded {
					e.Message = "Update completed."
				}
			} else if e.AttemptedAt != nil && time.Since(*e.AttemptedAt) > 25*time.Minute {
				e.Status = "unknown"
				e.Message = "Timed out waiting for the job. Agent paused; check Jobs before retrying."
			} else {
				return nil
			}
			return s.store.SaveBatch(ctx, b)
		}
		if e.Status != "pending" {
			continue
		}
		if b.StopRequested {
			e.Status = "not-started"
			e.Message = "Stopped before this update started."
			continue
		}
		if paused[e.AgentID] {
			e.Status = "paused"
			e.Message = "Agent paused after an unavailable or uncertain operation; other hosts continue."
			continue
		}
		c, err := s.store.Container(ctx, e.ContainerID)
		if errors.Is(err, sql.ErrNoRows) {
			e.Status = "failed"
			e.Message = "Container no longer available."
			return s.store.SaveBatch(ctx, b)
		}
		if err != nil {
			return err
		}
		a, err := s.store.Agent(ctx, e.AgentID)
		if err != nil {
			return err
		}
		if a.Status == "offline" {
			e.Status = "paused"
			e.Message = "Agent offline; remaining updates on this agent are paused."
			return s.store.SaveBatch(ctx, b)
		}
		if !c.UpdateAvailable || c.CurrentDigest == "" || c.RemoteDigest == "" {
			e.Status = "skipped"
			e.Message = "No verified update is available anymore."
			return s.store.SaveBatch(ctx, b)
		}
		active, err := s.store.AgentHasActiveMutation(ctx, e.AgentID)
		if err != nil {
			return err
		}
		if active {
			e.Status = "paused"
			e.Message = "Another update is active or unresolved on this agent. Check Jobs before retrying."
			return s.store.SaveBatch(ctx, b)
		}
		// performAction revalidates all workload and Compose policies and acquires the normal execution lock.
		e.Status = "dispatching"
		e.JobID = store.ID("job")
		now := time.Now()
		e.AttemptedAt = &now
		if err := s.store.SaveBatch(ctx, b); err != nil {
			return err
		}
		// Respect a stop requested while the preflight was being checked.
		fresh, err := s.store.Batch(ctx, b.ID)
		if err != nil {
			return err
		}
		if fresh.StopRequested {
			e.Status = "not-started"
			e.JobID = ""
			e.Message = "Stopped before dispatch."
			return s.store.SaveBatch(ctx, b)
		}
		j, status, err := s.performAction(ctx, c.ID, "update", workloadAction{Confirm: true, Scope: e.Scope}, e.JobID, b.RequestedBy, b.ID)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			e.Message = err.Error()
			recorded, lookup := s.store.Job(ctx, e.JobID)
			if lookup != nil && !errors.Is(lookup, sql.ErrNoRows) {
				return lookup
			}
			if lookup == nil && (recorded.Status == domain.StatusSucceeded || recorded.Status == domain.StatusFailed) {
				e.Status = recorded.Status
				e.Message = recorded.Error
			} else if status >= 400 && status < 500 {
				e.Status = "failed"
			} else {
				e.Status = "unknown"
			}
			if errors.Is(lookup, sql.ErrNoRows) {
				e.JobID = ""
			}

		} else {
			e.Status = j.Status
			e.Message = j.Error
			if e.Status == domain.StatusQueued {
				e.Status = "running"
			}
		}
		return s.store.SaveBatch(ctx, b)
	}
	b.Status = "finished"
	if b.StopRequested {
		b.Status = "stopped"
	}
	return s.store.SaveBatch(ctx, b)
}
