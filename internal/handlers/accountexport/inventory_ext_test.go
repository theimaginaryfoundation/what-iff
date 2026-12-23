package accountexport

// privateTablesNotExported is the swap point for a build's own tables: a private build replaces
// this file with one that says why each table its overlay adds to ent/schema is left out of the
// account export (see accountdeletion/inventory_ext.go for the same idea). The open-source build
// has none.
func privateTablesNotExported() map[string]string { return nil }
