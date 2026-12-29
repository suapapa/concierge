package auth

// Context keys for Gin (string keys to avoid import cycles with gin types in helpers).
const (
	CtxUserIDKey     = "conciergeUserID"
	CtxRoleKey       = "conciergeRole"
	CtxLegacyKey     = "conciergeLegacyBearer"
	CtxSessionIDKey  = "conciergeSessionID"
	CtxAuthMethodKey = "conciergeAuthMethod"
)

// RoleAdmin and RoleGuest match the database CHECK constraint.
const (
	RoleAdmin = "admin"
	RoleGuest = "guest"
)

// Authentication method values stored under CtxAuthMethodKey.
const (
	AuthMethodLegacy  = "legacy"
	AuthMethodAPIKey  = "api_key"
	AuthMethodSession = "session"
)
