package models

import "net/http"

// ErrorResponse represents an API error response
type ErrorResponse struct {
	// Error is DEPRECATED and duplicates Message. It is retained only so existing
	// clients that read it keep working; new clients should read Message and Code.
	// See ADR 0x020 — it is removed once nothing reads it.
	Error   string `json:"error"`
	Message string `json:"message,omitempty"`
	// Code is a stable, machine-readable error identifier (e.g. "quota_exceeded").
	// It is always populated — no omitempty, so a call site that fails to set one
	// surfaces as an empty string rather than silently vanishing from the payload.
	Code string `json:"code"`
	// Details contains optional structured error metadata for clients.
	Details any `json:"details,omitempty"`
}

// Error codes come in two tiers, per ADR 0x020.
//
// Specific codes name a single failure condition and are a contract: once
// published they are not renamed or repurposed, and clients may branch on them.
//
// Generic codes are derived from the HTTP status and are the default for call
// sites that have not been given a specific one. They are NOT stable branch
// targets — a call site may narrow from ErrCodeBadRequest to a specific code at
// any time, and that is not a breaking change. Clients must not branch on them.
const (
	// Generic — derived from status, not a stable branch target.
	ErrCodeBadRequest          = "bad_request"
	ErrCodeUnauthorized        = "unauthorized"
	ErrCodeForbidden           = "forbidden"
	ErrCodeNotFound            = "not_found"
	ErrCodeMethodNotAllowed    = "method_not_allowed"
	ErrCodeConflict            = "conflict"
	ErrCodePayloadTooLarge     = "payload_too_large"
	ErrCodeUnprocessableEntity = "unprocessable_entity"
	ErrCodeTooManyRequests     = "too_many_requests"
	ErrCodeInternalError       = "internal_error"
	ErrCodeBadGateway          = "bad_gateway"
	ErrCodeServiceUnavailable  = "service_unavailable"
	ErrCodeGatewayTimeout      = "gateway_timeout"

	// Fallbacks for statuses without a specific mapping above.
	ErrCodeClientError = "client_error"
	ErrCodeServerError = "server_error"

	// Specific — stable contracts clients may branch on. These three predate
	// this ADR and keep their original spelling. The handler packages still
	// define their own copies; those collapse onto these in phase 2.
	ErrCodeMessageTooLong = "message_too_long"
	ErrCodeQuotaExceeded  = "quota_exceeded"
	// ErrCodeModelNotInPlan is a model the account's plan does not include (ADR 0x062). Answered
	// with 403. Unlike quota_exceeded, waiting does not help: another model or another plan does.
	ErrCodeModelNotInPlan = "model_not_in_plan"
	// ErrCodeJobIntervalNotInPlan is a job schedule that runs more often than the account's plan
	// allows (ADR 0x062). Answered with 403.
	ErrCodeJobIntervalNotInPlan = "job_interval_not_in_plan"
	// ErrCodeModelWrongKind is a model chosen for a use its kind doesn't serve: a voice
	// or dictation model for chat, or a chat model for dictation (ADR 0x052).
	ErrCodeModelWrongKind = "model_wrong_kind"
	// ErrCodeAudioFormatUnsupported is a dictated clip in a format the dictation model
	// doesn't take; the client records WAV for that model instead (ADR 0x052 §10).
	ErrCodeAudioFormatUnsupported = "audio_format_unsupported"
	// ErrCodeClipTooLong is a dictated clip longer or larger than the dictation model takes.
	ErrCodeClipTooLong = "clip_too_long"
	// ErrCodeVoiceUnavailable is a reply that can't be read aloud: its personality has no
	// voice, or the voice's model is gone, unusable, or no longer offers it (ADR 0x052).
	ErrCodeVoiceUnavailable    = "voice_unavailable"
	ErrCodeSystemPromptTooLong = "system_prompt_too_long"
	// ErrCodeBuzzTermsRequired: a Buzz community has join terms the owner has not yet
	// accepted for the persona; details.policy carries them (ADR 0x028).
	ErrCodeBuzzTermsRequired = "buzz_terms_required"
	// ErrCodeJobParametersInvalid: a job's prompt, parameter definitions or values don't fit
	// together (ADR 0x044). Answered with 400; details is {"undefined_placeholders": [...],
	// "problems": [...]}.
	ErrCodeJobParametersInvalid = "job_parameters_invalid"
	// ErrCodeJobNeedsValues: the job can't be activated or run until every parameter has a value
	// (ADR 0x044). Answered with 409; details is {"missing_parameters": [...]}.
	ErrCodeJobNeedsValues = "job_needs_values"

	// ErrCodeMCPOAuthNotRequired: an MCP server whose sign-in was to be discovered didn't
	// ask for any (issue #517); it needs no authentication, or a token.
	ErrCodeMCPOAuthNotRequired = "mcp_oauth_not_required"
	// ErrCodeMCPOAuthClientIDRequired: an MCP server's sign-in was discovered, but its
	// authorization server can't register this app by itself: a client ID has to be typed in.
	ErrCodeMCPOAuthClientIDRequired = "mcp_oauth_client_id_required"
	// ErrCodeMCPOAuthDiscoveryFailed: an MCP server's sign-in settings couldn't be read from
	// it; the message says why, and they can be entered by hand.
	ErrCodeMCPOAuthDiscoveryFailed = "mcp_oauth_discovery_failed"

	// ErrCodeProviderNotConfigured: the request needed a model provider the
	// account has no key for. Details is {"provider": "<name>"}.
	ErrCodeProviderNotConfigured = "provider_not_configured"
	// ErrCodeUtilityModelNotSet: the request needed background work whose utility role has no
	// model chosen. Details is {"role": "<role>"}.
	ErrCodeUtilityModelNotSet = "utility_model_not_set"
	// ErrCodeUtilityRoleOff: the request needed background work whose utility role is switched
	// off. Details is {"role": "<role>"}.
	ErrCodeUtilityRoleOff = "utility_role_off"
	// ErrCodeUtilityModelUnavailable: the request needed background work whose utility role's
	// chosen model can't be used any more (turned off, its connection gone, or experimental after
	// the account opted out). Details is {"role": "<role>"}.
	ErrCodeUtilityModelUnavailable = "utility_model_unavailable"
	// ErrCodeReauthenticationRequired: the action needs the account owner to
	// confirm it (for example with the current password), and that confirmation
	// was missing or wrong. Answered with 403, not 401: the session is valid.
	ErrCodeReauthenticationRequired = "reauthentication_required"
	// ErrCodeAccountPendingDeletion: the account is scheduled for deletion and locked. Every
	// authenticated route but the deletion status/restore ones answers it with 403; the client
	// shows the restore screen. Details is {"scheduled_for": "<RFC 3339>"}.
	ErrCodeAccountPendingDeletion = "account_pending_deletion"
	// ErrCodeAccountDeletionCodeInvalid: the account-deletion code was wrong, expired or used up.
	ErrCodeAccountDeletionCodeInvalid = "account_deletion_code_invalid"
	// ErrCodeAccountDeletionNotSelfService: this account's deletion is managed elsewhere (for
	// example by the partner that provisioned it), so it cannot be requested here.
	ErrCodeAccountDeletionNotSelfService = "account_deletion_not_self_service"
	// ErrCodeSignupRestricted: this deployment does not accept a new account for this request,
	// either because its email domain is not on the sign-up policy or because sign-up is closed.
	// Answered with 403; existing accounts still sign in.
	ErrCodeSignupRestricted = "signup_restricted"

	// Why a provider connection could not be made: listing the provider's
	// models failed (ADR 0x027). Details is {"preset": "<id>"}.
	//
	// ErrCodeProviderUnreachable: nothing answered at the address, or it took
	// too long.
	ErrCodeProviderUnreachable = "provider_unreachable"
	// ErrCodeProviderKeyRejected: the provider answered and refused the key.
	ErrCodeProviderKeyRejected = "provider_key_rejected"
	// ErrCodeProviderIncompatible: something answered, but not as a server of
	// the connection's flavor would.
	ErrCodeProviderIncompatible = "provider_incompatible"
	// ErrCodeProviderUnavailable: the provider answered with a server error or a
	// rate limit; trying again later may work.
	ErrCodeProviderUnavailable = "provider_unavailable"
	// ErrCodeProviderAddressNotPublic: the address is on a private network, and
	// this deployment connects to public addresses only.
	ErrCodeProviderAddressNotPublic = "provider_address_not_public"
	// ErrCodeCustomAddressNotAllowed: this deployment does not let accounts
	// choose a provider's address.
	ErrCodeCustomAddressNotAllowed = "custom_address_not_allowed"
	// ErrCodeProviderConnectionExists: the account already has a connection to
	// that built-in provider, and has at most one; it edits that one instead.
	ErrCodeProviderConnectionExists = "provider_connection_exists"
	// ErrCodeJobRunLimitReached: a manual agent job run was refused because the
	// user used up the per-user job run window (429). Details is {"limit": n,
	// "window_seconds": s, "retry_at": "<RFC 3339>"}; retry_at is omitted when the
	// server cannot tell when the window frees a slot.
	ErrCodeJobRunLimitReached = "job_run_limit_reached"
	// ErrCodeJobAlreadyRunning: a manual agent job run was refused because a run
	// of the same job is already executing, on this or another API instance (409).
	ErrCodeJobAlreadyRunning = "job_already_running"
	// ErrCodeDefaultModelInUse: the change would take away the account's default
	// model (disabling it, or removing its connection); it chooses another
	// default first.
	ErrCodeDefaultModelInUse = "default_model_in_use"
	// ErrCodeConnectionNameTaken: the account already has a provider connection
	// by that name (ignoring case); it picks another.
	ErrCodeConnectionNameTaken = "connection_name_taken"
	// ErrCodeModelNameTaken: another of the connection's models, or the
	// deployment's own model of that provider, has that name (ignoring case).
	ErrCodeModelNameTaken = "model_name_taken"
	// ErrCodeNoModelSelected: the account has no model to run the turn on: the
	// chat names none and the account has no default, since it has not enabled
	// one yet.
	ErrCodeNoModelSelected = "no_model_selected"
	// ErrCodeContentBlocked: the deployment's content moderation refused the
	// turn (451): the message was not stored, or the run failed without saving
	// its reply. Details is {"stage": "input"|"output", "categories": [...],
	// "strikes": n, "strike_limit": n, "suspended": bool}; a deployment that
	// counts no strikes sends 0 for both.
	ErrCodeContentBlocked = "content_blocked"
	// ErrCodeModerationUnavailable: the deployment refuses turns it cannot
	// check, and its content moderation could not run (503). Retry later.
	ErrCodeModerationUnavailable = "moderation_unavailable"
)

// AllErrorCodes is every code this API can emit. It is the source the
// ErrorCode enum in openapi.yaml mirrors; TestErrorCodeEnumMatchesSpec fails if
// the two drift apart, so adding a code here without adding it to the spec (or
// the reverse) is caught rather than discovered by a client.
var AllErrorCodes = []string{
	// Generic — derived from status, not stable branch targets.
	ErrCodeBadRequest,
	ErrCodeUnauthorized,
	ErrCodeForbidden,
	ErrCodeNotFound,
	ErrCodeMethodNotAllowed,
	ErrCodeConflict,
	ErrCodePayloadTooLarge,
	ErrCodeUnprocessableEntity,
	ErrCodeTooManyRequests,
	ErrCodeInternalError,
	ErrCodeBadGateway,
	ErrCodeServiceUnavailable,
	ErrCodeGatewayTimeout,
	ErrCodeClientError,
	ErrCodeServerError,

	// Specific — stable contracts clients may branch on.
	ErrCodeMessageTooLong,
	ErrCodeQuotaExceeded,
	ErrCodeModelNotInPlan,
	ErrCodeJobIntervalNotInPlan,
	ErrCodeSystemPromptTooLong,
	ErrCodeBuzzTermsRequired,
	ErrCodeProviderNotConfigured,
	ErrCodeUtilityModelNotSet,
	ErrCodeUtilityRoleOff,
	ErrCodeUtilityModelUnavailable,
	ErrCodeModelWrongKind,
	ErrCodeAudioFormatUnsupported,
	ErrCodeClipTooLong,
	ErrCodeVoiceUnavailable,
	ErrCodeReauthenticationRequired,
	ErrCodeAccountPendingDeletion,
	ErrCodeAccountDeletionCodeInvalid,
	ErrCodeAccountDeletionNotSelfService,
	ErrCodeSignupRestricted,
	ErrCodeProviderUnreachable,
	ErrCodeProviderKeyRejected,
	ErrCodeProviderIncompatible,
	ErrCodeProviderUnavailable,
	ErrCodeProviderAddressNotPublic,
	ErrCodeCustomAddressNotAllowed,
	ErrCodeProviderConnectionExists,
	ErrCodeJobParametersInvalid,
	ErrCodeJobNeedsValues,
	ErrCodeJobRunLimitReached,
	ErrCodeJobAlreadyRunning,
	ErrCodeDefaultModelInUse,
	ErrCodeConnectionNameTaken,
	ErrCodeModelNameTaken,
	ErrCodeNoModelSelected,
	ErrCodeContentBlocked,
	ErrCodeModerationUnavailable,
	ErrCodeMCPOAuthNotRequired,
	ErrCodeMCPOAuthClientIDRequired,
	ErrCodeMCPOAuthDiscoveryFailed,
}

// genericErrorCodes maps HTTP statuses to their generic code.
var genericErrorCodes = map[int]string{
	http.StatusBadRequest:            ErrCodeBadRequest,
	http.StatusUnauthorized:          ErrCodeUnauthorized,
	http.StatusForbidden:             ErrCodeForbidden,
	http.StatusNotFound:              ErrCodeNotFound,
	http.StatusMethodNotAllowed:      ErrCodeMethodNotAllowed,
	http.StatusConflict:              ErrCodeConflict,
	http.StatusRequestEntityTooLarge: ErrCodePayloadTooLarge,
	http.StatusUnprocessableEntity:   ErrCodeUnprocessableEntity,
	http.StatusTooManyRequests:       ErrCodeTooManyRequests,
	http.StatusInternalServerError:   ErrCodeInternalError,
	http.StatusBadGateway:            ErrCodeBadGateway,
	http.StatusServiceUnavailable:    ErrCodeServiceUnavailable,
	http.StatusGatewayTimeout:        ErrCodeGatewayTimeout,
}

// GenericErrorCode returns the generic error code for an HTTP status. Statuses
// without an explicit mapping fall back to their class so that every error
// response carries a code; a non-error status yields ErrCodeInternalError, since
// reaching the error path with one is itself a bug.
func GenericErrorCode(statusCode int) string {
	if code, ok := genericErrorCodes[statusCode]; ok {
		return code
	}
	switch {
	case statusCode >= 500:
		return ErrCodeServerError
	case statusCode >= 400:
		return ErrCodeClientError
	default:
		return ErrCodeInternalError
	}
}
