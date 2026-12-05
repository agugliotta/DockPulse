package domain

import "time"

type BatchEntry struct {
	ContainerID string     `json:"container_id"`
	Name        string     `json:"name"`
	AgentID     string     `json:"agent_id"`
	Scope       string     `json:"scope"`
	Status      string     `json:"status"`
	Message     string     `json:"message"`
	JobID       string     `json:"job_id,omitempty"`
	AttemptedAt *time.Time `json:"attempted_at,omitempty"`
}

type Batch struct {
	ID            string       `json:"id"`
	RequestID     string       `json:"request_id"`
	Status        string       `json:"status"`
	StopRequested bool         `json:"stop_requested"`
	RequestedBy   string       `json:"requested_by"`
	CreatedAt     time.Time    `json:"created_at"`
	Entries       []BatchEntry `json:"entries"`
}
