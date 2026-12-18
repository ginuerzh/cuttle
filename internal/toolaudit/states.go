package toolaudit

// AuditState values recorded in requests.tool_audit_state. Unknown is the
// empty pre-phase-2/legacy value and is never written by the recorder.
const (
	AuditStateUnknown     = ""
	AuditStateOK          = "ok"
	AuditStateOff         = "off"
	AuditStateSkipped     = "skipped"
	AuditStateUnavailable = "unavailable"
)
