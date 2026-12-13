package datastore

import "github.com/theimaginaryfoundation/what-iff/internal/models"

// Context depth (ADR 0x056) is a nillable enum column on the personality (its default) and the
// chat (an override). These convert between the entity enums and models.ContextDepth.

// entContextDepth converts a depth to an entity's enum pointer; nil and invalid values are nil.
func entContextDepth[T ~string](v *models.ContextDepth) *T {
	if v == nil || !v.Valid() {
		return nil
	}
	out := T(*v)
	return &out
}

// contextDepthFromEnt reads an entity's context_depth column; nil and unknown values are nil.
func contextDepthFromEnt[T ~string](v *T) *models.ContextDepth {
	if v == nil {
		return nil
	}
	d := models.ContextDepth(*v)
	return models.NormalizedContextDepth(&d)
}
