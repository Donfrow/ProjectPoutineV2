package main

import (
	"net/http"
	"strings"
)

// Only named staff endpoints cross this gateway. New methods or routes require
// explicit review even if the upstream adds them under an existing role.
var routes = func() *http.ServeMux {
	mux := http.NewServeMux()
	for _, pattern := range []string{
		"GET /api/admin",
		"GET /api/admin/setup",
		"POST /api/admin/setup",
		"POST /api/admin/setup/preview",
		"POST /api/admin/dial/check",
		"POST /api/agent/dial/check",
		"POST /api/agent/phone/lease",
		"POST /api/agent/dial/manual",
		"POST /api/agent/dial/transfer",
		"GET /api/admin/callback-policy",
		"GET /api/admin/connectors",
		"GET /api/admin/disposition-groups",
		"GET /api/admin/dispositions",
		"GET /api/admin/history",
		"GET /api/admin/services",
		"GET /api/admin/queue-insights",
		"GET /api/admin/delivery-health",
		"GET /api/admin/worker-health",
		"POST /api/directory/contacts",
		"POST /api/directory/rows",
		"GET /api/admin/campaigns",
		"POST /api/admin/campaigns/save",
		"POST /api/admin/campaigns/remove",
		"POST /api/admin/campaigns/intake",
		"GET /api/admin/priority/{id}",
		"POST /api/admin/priority/{id}",
		"POST /api/agent/updates/ticket",
		"GET /api/agent/updates/stream",
		"GET /api/supervisor/updates/stream",
		"POST /api/agent/updates/redeem",
		"POST /api/supervisor/updates/ticket",
		"POST /api/supervisor/updates/redeem",
		"GET /api/admin/interaction-log/{id}",
		"GET /api/admin/schedules",
		"POST /api/admin/schedules",
		"POST /api/admin/schedules/evaluate",
		"POST /api/admin/schedules/remove",
		"GET /api/admin/jobs",
		"POST /api/admin/jobs/{id}/retry",
		"GET /api/admin/media-library",
		"GET /api/admin/media-library/{id}",
		"POST /api/admin/media-library/upload",
		"POST /api/admin/media-library/assign",
		"POST /api/admin/media-library/remove",
		"GET /api/admin/intake/{id}",
		"GET /api/admin/operations",
		"GET /api/admin/sms/bindings",
		"GET /api/admin/voicemail/quality-queues",
		"GET /api/admin/workflows",
		"GET /api/admin/rehearsals",
		"POST /api/admin/workflows/{id}/rehearsals",
		"GET /api/admin/workflows/{id}/rehearsals/{request}",
		"GET /api/admin/workflows/{id}/rehearsals/{request}/prompt",
		"POST /api/admin/workflows/{id}/rehearsals/{request}/advance",
		"GET /api/admin/workflows/catalog",
		"GET /api/admin/workflows/{id}",
		"GET /api/admin/workflows/{id}/revisions/{number}",
		"GET /api/admin/workflows/{id}/runs",
		"GET /api/admin/workflows/{id}/voice-runs",
		"GET /api/agent",
		"GET /api/agent/history",
		"GET /api/agent/callback-pauses",
		"GET /api/agent/chat/{interactionId}",
		"GET /api/agent/connectors/{kind}/{task}",
		"GET /api/agent/connectors/whatsapp/{task}/replies",
		"POST /api/agent/connectors/whatsapp/{task}/replies",
		"GET /api/agent/quality",
		"GET /api/agent/quality/{id}",
		"POST /api/agent/quality/{id}",
		"GET /api/agent/email/{task}",
		"GET /api/agent/email/{task}/replies/{request}",
		"GET /api/agent/sms/{interactionId}",
		"GET /api/agent/voice/callback/reservation",
		"GET /api/agent/voicemail/{id}/audio",
		"GET /api/agent/voicemail/{id}/return",
		"GET /api/quality",
		"GET /api/quality/evidence/{id}",
		"GET /api/quality/evidence/{id}/feedback",
		"POST /api/quality/evidence/{id}/feedback",
		"GET /api/quality/recordings",
		"GET /api/quality/recordings/{id}",
		"GET /api/quality/scorecards",
		"GET /api/quality/scorecards/{id}/versions/{number}",
		"GET /api/quality/voicemail/{id}/audio",
		"GET /api/quality/voicemails",
		"GET /api/reporting",
		"GET /api/reporting/analysis",
		"GET /api/reporting/records",
		"GET /api/reporting/callback-queues",
		"GET /api/reporting/callbacks",
		"GET /api/reporting/exports/{id}",
		"GET /api/supervisor",
		"GET /api/supervisor/work",
		"GET /api/supervisor/callback-pauses",
		"GET /api/supervisor/callback-queues",
		"GET /api/supervisor/callbacks",
		"GET /api/supervisor/media",
		"POST /api/admin/agents",
		"POST /api/admin/chat/invites",
		"POST /api/admin/disposition-groups",
		"POST /api/admin/dispositions",
		"POST /api/admin/interactions",
		"POST /api/admin/media-grants",
		"POST /api/admin/members",
		"POST /api/admin/operations/scopes",
		"POST /api/admin/operations/users",
		"POST /api/admin/queues",
		"POST /api/admin/recording-grants",
		"POST /api/admin/sms/bindings",
		"POST /api/admin/voicemail/quality-queues",
		"POST /api/admin/voicemail/{id}/purge",
		"POST /api/admin/workflows",
		"POST /api/admin/workflows/preview",
		"POST /api/admin/workflows/{id}/publish",
		"POST /api/admin/workflows/{id}/publish-voice",
		"POST /api/admin/workflows/{id}/runs",
		"POST /api/admin/workflows/{id}/save",
		"POST /api/admin/workspaces/{id}/remove",
		"POST /api/agent/accept",
		"POST /api/agent/availability",
		"POST /api/agent/chat/{interactionId}/messages",
		"POST /api/agent/complete",
		"POST /api/agent/decline",
		"POST /api/agent/email/{task}/replies",
		"POST /api/agent/next",
		"POST /api/agent/position",
		"POST /api/agent/presence",
		"POST /api/agent/recording",
		"POST /api/agent/sms/{interactionId}/replies",
		"POST /api/agent/tools",
		"POST /api/agent/voice",
		"POST /api/agent/voice/answer",
		"POST /api/agent/voice/browser/poll",
		"POST /api/agent/voice/browser/recover",
		"POST /api/agent/voice/browser/recover/status",
		"POST /api/agent/voice/browser/start",
		"POST /api/agent/voice/callback/browser/poll",
		"POST /api/agent/voice/callback/browser/start",
		"POST /api/agent/voice/callback/call-later",
		"POST /api/agent/voice/callback/cancel",
		"POST /api/agent/voice/callback/end",
		"POST /api/agent/voice/callback/reserve",
		"POST /api/agent/voice/end",
		"POST /api/agent/voice/hold",
		"POST /api/agent/voice/transfer",
		"POST /api/agent/voice/transfer/status",
		"POST /api/agent/voice/transfer/targets",
		"POST /api/agent/voicemail/{id}/return",
		"POST /api/agent/wrap",
		"POST /api/quality/evidence/{id}/evaluate",
		"POST /api/quality/scorecards",
		"POST /api/quality/scorecards/{id}/versions",
		"POST /api/quality/survey-review",
		"POST /api/reporting/exports",
		"POST /api/supervisor/media",
		"PUT /api/admin/callback-policy",
	} {
		mux.HandleFunc(pattern, func(http.ResponseWriter, *http.Request) {})
	}
	return mux
}()

// The two directory routes enforce book access and personal ownership in
// their service. The workspace host must still match the signed-in role.
func workspaceRoleAllowed(resource, role string) bool {
	if resource == "directory" {
		return role == "agent" || role == "supervisor" || role == "admin"
	}
	return resource == role
}

func allowedRoute(r *http.Request) bool {
	// DPL-4. Phone inputs are body-only, never forward a dial query string.
	if (r.URL.RawQuery != "" || r.URL.ForceQuery) && (strings.Contains(r.URL.Path, "/dial/") || r.URL.Path == "/api/agent/phone/lease") {
		return false
	}
	if r.Method != "GET" && r.Method != "POST" && r.Method != "PUT" {
		return false
	}
	_, pattern := routes.Handler(r)
	return pattern != ""
}
