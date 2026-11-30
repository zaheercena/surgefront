package control

import "time"

// Upstream is an origin base URL.
type Upstream struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	URL            string    `json:"url"`
	HealthPath     string    `json:"health_path,omitempty"`
	HealthInterval string    `json:"health_interval,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// QueueView is the queue configuration stored on a policy.
type QueueView struct {
	Discipline      string `json:"discipline"`
	Capacity        int    `json:"capacity"`
	AdmissionCount  int    `json:"admission_count"`
	AdmissionWindow string `json:"admission_window"`
	MaxAdmitted     int    `json:"max_admitted"`
	SessionTTL      string `json:"session_ttl"`
	AdmissionTTL    string `json:"admission_ttl"`
	TokenTTL        string `json:"token_ttl"`
	MaxPriority     int    `json:"max_priority"`
	Priority        int    `json:"priority"`
	Replay          string `json:"replay"`
	Overflow        string `json:"overflow"`
	OnError         string `json:"on_error"`
}

// Policy is a bypass, reject, or queue rule.
type Policy struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Action      string     `json:"action"`
	Enabled     bool       `json:"enabled"`
	ActiveFrom  *time.Time `json:"active_from,omitempty"`
	ActiveUntil *time.Time `json:"active_until,omitempty"`
	Queue       *QueueView `json:"queue,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`

	window       time.Duration
	sessionTTL   time.Duration
	admissionTTL time.Duration
	tokenTTL     time.Duration
}

// Domain is one hostname owned by the organization.
type Domain struct {
	ID              string    `json:"id"`
	Host            string    `json:"host"`
	UpstreamID      string    `json:"upstream_id"`
	DefaultPolicyID string    `json:"default_policy_id,omitempty"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Route is a path rule on a domain.
type Route struct {
	ID        string    `json:"id"`
	Path      string    `json:"path"`
	Match     string    `json:"match"`
	Methods   []string  `json:"methods"`
	PolicyID  string    `json:"policy_id"`
	Stream    bool      `json:"stream"`
	Position  int       `json:"position"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Campaign is a scheduled policy override.
type Campaign struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	Status      string           `json:"status"`
	StartsAt    *time.Time       `json:"starts_at,omitempty"`
	EndsAt      *time.Time       `json:"ends_at,omitempty"`
	Targets     []CampaignTarget `json:"targets,omitempty"`
	CreatedAt   time.Time        `json:"created_at"`
	UpdatedAt   time.Time        `json:"updated_at"`
}

// CampaignTarget binds a campaign to a domain or to one route.
type CampaignTarget struct {
	ID        string    `json:"id"`
	PolicyID  string    `json:"policy_id"`
	DomainID  string    `json:"domain_id"`
	RouteID   string    `json:"route_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// AuditEvent is one control-plane mutation.
type AuditEvent struct {
	ID           string    `json:"id"`
	ActorKeyID   string    `json:"actor_key_id,omitempty"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type pageBody struct {
	Data       any    `json:"data"`
	NextCursor string `json:"next_cursor,omitempty"`
}
