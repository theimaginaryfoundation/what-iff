package accountdeletion

// privatePurgeSteps and privateNotUserData are the swap point for a build's own tables: a private
// build replaces this file with one that returns the purge steps for the tables its overlay adds to
// ent/schema, and the tables among them that hold no account's data. CheckInventory then covers
// them too, so the same inventory test fails there when an overlay table is left out. The
// open-source build has no such tables.
func privatePurgeSteps() []Step { return nil }

func privateNotUserData() map[string]string { return nil }
