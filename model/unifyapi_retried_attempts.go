package model

import "gorm.io/gorm"

// The start of other.sla on the error row of an attempt that another attempt
// followed (common.SLAAttemptRecord). A counter row for refused requests also
// has final false, but no attempt, so it does not match.
const retriedAttemptPattern = `%"sla":{"final":false,"attempt":%`

// withoutRetriedAttempts leaves out failed attempts the client never received:
// the request went on to another channel and has a row of its own for how it
// ended. Shown to a customer they read as failed requests. Operator views, the
// SLA figures and channel health keep them.
func withoutRetriedAttempts(tx *gorm.DB) *gorm.DB {
	return tx.Where("(logs.type <> ? OR logs.other IS NULL OR logs.other NOT LIKE ?)", LogTypeError, retriedAttemptPattern)
}
