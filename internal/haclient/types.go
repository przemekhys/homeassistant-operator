package haclient

import (
	"encoding/json"
	"sort"
)

// AuthUser is an identity returned by Home Assistant's authenticated user API.
type AuthUser struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Username string   `json:"username"`
	IsOwner  bool     `json:"is_owner"`
	IsAdmin  bool     `json:"is_admin"`
	IsActive bool     `json:"is_active"`
	GroupIDs []string `json:"group_ids"`
}

// OnboardingStep represents a step in the onboarding array returned by GET /api/onboarding.
type OnboardingStep struct {
	Step string `json:"step"`
	Done bool   `json:"done"`
}

// CreateUserRequest represents POST /api/onboarding/users request
type CreateUserRequest struct {
	ClientID string `json:"client_id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Password string `json:"password"`
	Language string `json:"language"`
}

// CreateUserResponse represents POST /api/onboarding/users response
type CreateUserResponse struct {
	AuthCode string `json:"auth_code"`
}

// TokenRequest represents form data for POST /auth/token
type TokenRequest struct {
	GrantType string
	Code      string
	ClientID  string
}

// TokenResponse represents POST /auth/token response
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

// LongLivedTokenRequest represents POST /api/auth/long_lived_access_token request
type LongLivedTokenRequest struct {
	ClientName string `json:"client_name"`
	Lifespan   int    `json:"lifespan"` // days
}

// LongLivedTokenResponse is returned as plain string
type LongLivedTokenResponse struct {
	Token string
}

// CoreConfigRequest contains the requested settings for config/core/update.
type CoreConfigRequest struct {
	LocationName string   `json:"location_name,omitempty"`
	Latitude     *float64 `json:"latitude,omitempty"`
	Longitude    *float64 `json:"longitude,omitempty"`
	Elevation    *int     `json:"elevation,omitempty"`
	UnitSystem   string   `json:"unit_system,omitempty"` // "metric" or "us_customary"
	Currency     string   `json:"currency,omitempty"`
	TimeZone     string   `json:"time_zone,omitempty"`
	Country      string   `json:"country,omitempty"`
}

// AnalyticsRequest represents POST /api/onboarding/analytics request
type AnalyticsRequest struct {
	// Empty body for disabling analytics, or can include preferences field
	Preferences *AnalyticsPreferences `json:"preferences,omitempty"`
}

// AnalyticsPreferences defines analytics preferences
type AnalyticsPreferences struct {
	Base        bool `json:"base,omitempty"`
	Diagnostics bool `json:"diagnostics,omitempty"`
	Usage       bool `json:"usage,omitempty"`
	Statistics  bool `json:"statistics,omitempty"`
}

// ConfigResponse represents GET /api/config response
// Contains Home Assistant configuration including loaded components
type ConfigResponse struct {
	Components            []string `json:"components"`
	State                 string   `json:"state,omitempty"`
	Version               string   `json:"version"`
	LocationName          string   `json:"location_name"`
	TimeZone              string   `json:"time_zone"`
	Country               string   `json:"country"`
	ConfigDir             string   `json:"config_dir"`
	WhitelistExternalDirs []string `json:"whitelist_external_dirs"`
}

// ConfigEntry represents a config entry from GET /api/config/config_entries/entry
type ConfigEntry struct {
	EntryID string `json:"entry_id"`
	Domain  string `json:"domain"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Source  string `json:"source"`
	// Reason explains a failed State. Home Assistant sends null when it has none.
	// It can be free text from the integration, so it must not be published.
	Reason string `json:"reason"`
	// SupportsReconfigure tells whether the integration has a reconfigure flow. It is
	// also false while Home Assistant has not loaded the integration's config flow.
	SupportsReconfigure bool `json:"supports_reconfigure"`
}

// EntityRegistryEntry represents one entry from the Home Assistant entity registry.
// Platform identifies the integration that created the entity; UniqueID is the
// platform-scoped identifier Home Assistant uses to reconnect the registry entry
// to an entity definition.
type EntityRegistryEntry struct {
	EntityID      string `json:"entity_id"`
	Platform      string `json:"platform"`
	UniqueID      string `json:"unique_id"`
	ConfigEntryID string `json:"config_entry_id"`
}

// EntityState represents one entry from GET /api/states.
type EntityState struct {
	EntityID string `json:"entity_id"`
	State    string `json:"state"`
}

// FlowResponse represents a response from Config Entry Flow API
type FlowResponse struct {
	FlowID      string          `json:"flow_id"`
	Type        string          `json:"type"`
	StepID      string          `json:"step_id,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	Title       string          `json:"title"`
	Result      json.RawMessage `json:"result"`
	Version     int             `json:"version"`
	DataSchema  []FlowField     `json:"data_schema,omitempty"`
	Errors      json.RawMessage `json:"errors,omitempty"`
	MenuOptions json.RawMessage `json:"menu_options,omitempty"`
}

// MenuOptionNames returns the option keys of a menu step. Home Assistant sends
// menu_options either as a list of keys or as a map of key to label.
func (f *FlowResponse) MenuOptionNames() []string {
	if len(f.MenuOptions) == 0 {
		return nil
	}
	var list []string
	if err := json.Unmarshal(f.MenuOptions, &list); err == nil {
		return list
	}
	var labelled map[string]any
	if err := json.Unmarshal(f.MenuOptions, &labelled); err != nil {
		return nil
	}
	names := make([]string, 0, len(labelled))
	for name := range labelled {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// FormErrors returns the errors of a rejected form, keyed by field name ("base"
// for the whole form). It is empty when the form was not rejected.
func (f *FlowResponse) FormErrors() map[string]any {
	var formErrors map[string]any
	if err := json.Unmarshal(f.Errors, &formErrors); err != nil {
		return nil
	}
	return formErrors
}

// FlowField represents a field in a config flow step
type FlowField struct {
	Name        string          `json:"name"`
	Required    bool            `json:"required"`
	Type        string          `json:"type"`
	Selector    map[string]any  `json:"selector,omitempty"`
	Description json.RawMessage `json:"description,omitempty"`
	Default     json.RawMessage `json:"default,omitempty"`
	ValueMin    *float64        `json:"value_min,omitempty"`
	ValueMax    *float64        `json:"value_max,omitempty"`
	// Schema holds the fields of a section (type "expandable").
	Schema []FlowField `json:"schema,omitempty"`
	// Visible is the condition under which the field is shown. Home Assistant drops
	// the value of a hidden field without reporting it.
	Visible json.RawMessage `json:"visible,omitempty"`
}

// Prefilled returns the value Home Assistant shows in the field before the user edits
// it: the suggested value, which is the current one, or else the default. It returns
// nil when there is neither. The value can be a secret.
func (f *FlowField) Prefilled() any {
	var description struct {
		SuggestedValue any `json:"suggested_value"`
	}
	if err := json.Unmarshal(f.Description, &description); err == nil && description.SuggestedValue != nil {
		return description.SuggestedValue
	}
	var fallback any
	if err := json.Unmarshal(f.Default, &fallback); err != nil {
		return nil
	}
	return fallback
}

// IsConditional reports whether Home Assistant may hide the field and drop its value.
func (f *FlowField) IsConditional() bool {
	return len(f.Visible) > 0 && string(f.Visible) != "null" && string(f.Visible) != "true"
}

// ConfigEntryResult represents the result field from a successful create_entry flow response
type ConfigEntryResult struct {
	EntryID string `json:"entry_id"`
	Domain  string `json:"domain"`
	Title   string `json:"title"`
}

// WebSocketResponse represents a generic HA WebSocket command response.
type WebSocketResponse struct {
	ID      int64           `json:"id"`
	Type    string          `json:"type"`
	Success bool            `json:"success"`
	Result  json.RawMessage `json:"result"`
	Error   *WSError        `json:"error,omitempty"`
}

// WSError represents the error object inside a failed WebSocket response.
type WSError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// DashboardMode identifies how Home Assistant manages a Lovelace dashboard.
type DashboardMode string

const (
	// DashboardModeStorage identifies a dashboard whose configuration is stored by Home Assistant.
	DashboardModeStorage DashboardMode = "storage"
)

// Dashboard represents Lovelace dashboard metadata returned by Home Assistant.
type Dashboard struct {
	ID              string        `json:"id,omitempty"`
	URLPath         string        `json:"url_path"`
	Mode            DashboardMode `json:"mode,omitempty"`
	Title           string        `json:"title"`
	Icon            string        `json:"icon,omitempty"`
	ShowInSidebar   bool          `json:"show_in_sidebar"`
	RequireAdmin    bool          `json:"require_admin"`
	AllowSingleWord bool          `json:"-"`
}

// BackupSchedule represents the schedule section of HA backup config
type BackupSchedule struct {
	Recurrence string   `json:"recurrence"`
	Days       []string `json:"days,omitempty"`
	Time       *string  `json:"time"`
}

// BackupRetention represents the retention section of HA backup config
type BackupRetention struct {
	Copies *int `json:"copies"` // null = unlimited
	Days   *int `json:"days"`   // null = unlimited
}

// BackupCreateConfig represents the create_backup section of HA backup config
type BackupCreateConfig struct {
	IncludeDatabase  *bool           `json:"include_database,omitempty"`
	AgentIDs         []string        `json:"agent_ids,omitempty"`
	Password         *string         `json:"password,omitempty"`
	IncludeAddons    json.RawMessage `json:"include_addons,omitempty"`
	IncludeAllAddons *bool           `json:"include_all_addons,omitempty"`
	IncludeFolders   json.RawMessage `json:"include_folders,omitempty"`
}

// BackupConfig represents the full HA backup configuration
type BackupConfig struct {
	Schedule     BackupSchedule               `json:"schedule"`
	Retention    BackupRetention              `json:"retention"`
	CreateBackup BackupCreateConfig           `json:"create_backup"`
	Agents       map[string]BackupAgentConfig `json:"agents"`
}

// BackupAgentConfig represents the independently configured protection of an agent.
type BackupAgentConfig struct {
	Protected *bool `json:"protected"`
}

// BackupAgent is a destination advertised by Home Assistant. Its presence only
// proves discovery; a later backup can still fail at that destination.
type BackupAgent struct {
	ID   string `json:"agent_id"`
	Name string `json:"name"`
}

// BackupArchive records the observable part of a completed native backup.
// Agent data is reconstructed by HA and is not a durable operation ledger.
type BackupArchive struct {
	ID                    string                     `json:"backup_id"`
	Date                  string                     `json:"date"`
	HomeAssistantVersion  string                     `json:"homeassistant_version"`
	DatabaseIncluded      *bool                      `json:"database_included"`
	HomeAssistantIncluded *bool                      `json:"homeassistant_included"`
	Folders               []string                   `json:"folders"`
	Addons                []json.RawMessage          `json:"addons"`
	FailedFolders         []string                   `json:"failed_folders"`
	FailedAddons          []json.RawMessage          `json:"failed_addons"`
	Agents                map[string]BackupAgentCopy `json:"agents"`
	FailedAgentIDs        []string                   `json:"failed_agent_ids"`
	Automatic             bool                       `json:"with_automatic_settings"`
}

type BackupAgentCopy struct {
	Protected bool  `json:"protected"`
	Size      int64 `json:"size"`
}

// BackupInfo is deliberately narrow: it contains evidence HA exposes without
// claiming that the response is a complete backup-attempt history.
type BackupInfo struct {
	State                        string          `json:"state"`
	Backups                      []BackupArchive `json:"backups"`
	AgentErrors                  map[string]any  `json:"agent_errors"`
	LastAttemptedAutomaticBackup *string         `json:"last_attempted_automatic_backup"`
	LastCompletedAutomaticBackup *string         `json:"last_completed_automatic_backup"`
	LastActionEvent              map[string]any  `json:"last_action_event"`
}

// BackupDetails is the bounded response for one archive lookup.
type BackupDetails struct {
	Backup      BackupArchive  `json:"backup"`
	AgentErrors map[string]any `json:"agent_errors"`
}

type BackupGenerateResult struct {
	JobID string `json:"backup_job_id"`
}

// BackupConfigRequest represents the request for backup/config/update
type BackupConfigRequest struct {
	Schedule     *BackupSchedule     `json:"schedule,omitempty"`
	Retention    *BackupRetention    `json:"retention,omitempty"`
	CreateBackup *BackupCreateConfig `json:"create_backup,omitempty"`
}
