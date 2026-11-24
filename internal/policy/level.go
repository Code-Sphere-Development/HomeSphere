package policy

// DecideLevel is the shared access decision of lists with levels (task
// lists, calendars): a disabled subject gets none, an admin top; otherwise
// the subject's own user entry if there is one, else the highest level of
// its roles by rank, else none. grant extracts user id, role id and level
// of an entry (exactly one of the ids is set).
func DecideLevel[E any, L comparable](sub Subject, entries []E, none, top L, rank func(L) int,
	grant func(E) (userID, roleID string, level L)) L {
	if sub.Disabled {
		return none
	}
	if sub.IsAdmin {
		return top
	}
	roles := make(map[string]bool, len(sub.RoleIDs))
	for _, r := range sub.RoleIDs {
		roles[r] = true
	}
	best := none
	for _, e := range entries {
		u, r, l := grant(e)
		if u != "" && u == sub.UserID {
			return l
		}
		if r != "" && roles[r] && rank(l) > rank(best) {
			best = l
		}
	}
	return best
}
