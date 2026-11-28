package models

import "context"

// WriteContext preserves trace values but intentionally detaches cancellation and
// deadlines: a disconnected client must not cancel an audit write mid-flight.
// Use this for the entire transaction, including reads that precede a write.
// There are currently no explicit transactions in this service.
func WriteContext(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }
