// Package matterit holds the integration test of the Matter plugin
// (plugins/matter, built from plugins-src/matter): the real plugin under a Go
// test core commissions virtual matter.js devices by code, controls them and
// receives their button events. The tests carry the build tag matterit and
// run in Docker with `make test-matter` (they need node, the built plugin and
// multicast inside one network namespace).
package matterit
