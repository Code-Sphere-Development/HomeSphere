//go:build race

package health

// raceBuild: the race detector slows SQLite (pure Go) down by ~30x.
const raceBuild = true
