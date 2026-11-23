package launcher

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// UIDBase is the UID (and GID) of the first plugin; plugin n gets
// UIDBase+n. MaxPlugins bounds n, keeping plugin UIDs clear of other
// ranges.
const (
	UIDBase    = 20000
	MaxPlugins = 10000
)

// uidMap assigns plugin IDs their UIDs; it is persisted as
// <data>/launcher/uids.json so a plugin keeps owning its data. A purged
// plugin's UID stays in the map under retiredKey(uid) (not a plugin ID):
// files the plugin left outside its data directory may still be owned by
// it, so no other plugin ever gets it.
type uidMap map[string]int

// retiredPrefix starts the key of a retired UID; ":" is never part of a
// plugin ID.
const retiredPrefix = "retired:"

// retiredKey is the uidMap key that keeps uid retired.
func retiredKey(uid int) string { return retiredPrefix + strconv.Itoa(uid) }

// retire drops the assignment of id and keeps its UID retired; it returns
// the UID (false if id had none).
func (m uidMap) retire(id string) (int, bool) {
	uid, ok := m[id]
	if !ok {
		return 0, false
	}
	delete(m, id)
	m[retiredKey(uid)] = uid
	return uid, true
}

// parseUIDs reads uids.json and rejects anything the launcher would not
// have written: invalid IDs, UIDs outside the plugin range, shared UIDs.
func parseUIDs(raw []byte) (uidMap, error) {
	var m map[string]int
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("launcher: uids.json: %w", err)
	}
	out := uidMap{}
	seen := map[int]string{}
	for id, uid := range m {
		validKey := ValidPluginID(id) || (strings.HasPrefix(id, retiredPrefix) && id == retiredKey(uid))
		if !validKey || !inPluginRange(uid) {
			return nil, fmt.Errorf("launcher: uids.json: invalid entry %q: %d", id, uid)
		}
		if other, dup := seen[uid]; dup {
			return nil, fmt.Errorf("launcher: uids.json: %q and %q share uid %d", id, other, uid)
		}
		seen[uid] = id
		out[id] = uid
	}
	return out, nil
}

func (m uidMap) marshal() ([]byte, error) { return json.Marshal(m) }

// assign returns the UID of id, assigning the lowest free one to a new ID:
// a UID is free if no ID has it, it is not retired and taken(uid) is false
// (taken covers UIDs still in use outside the map, such as owners of
// plugin directories).
// changed reports a new assignment (to persist).
func (m uidMap) assign(id string, taken func(uid int) bool) (uid int, changed bool, err error) {
	if uid, ok := m[id]; ok {
		return uid, false, nil
	}
	used := make(map[int]bool, len(m))
	for _, u := range m {
		used[u] = true
	}
	for n := range MaxPlugins {
		if u := UIDBase + n; !used[u] && !taken(u) {
			m[id] = u
			return u, true, nil
		}
	}
	return 0, false, fmt.Errorf("launcher: all %d plugin uids are taken", MaxPlugins)
}

// owner returns the ID that has uid, if any.
func (m uidMap) owner(uid int) (string, bool) {
	for id, u := range m {
		if u == uid {
			return id, true
		}
	}
	return "", false
}

// inPluginRange reports whether uid is a plugin UID.
func inPluginRange(uid int) bool { return uid >= UIDBase && uid < UIDBase+MaxPlugins }
