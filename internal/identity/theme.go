package identity

import "context"

// Colour schemes a user or client can choose (User.Theme, Client.Theme).
const (
	ThemeLight = "light"
	ThemeDark  = "dark"
	ThemeAuto  = "auto" // follow the system setting; the default
)

// ValidTheme reports whether t is a known colour scheme.
func ValidTheme(t string) bool {
	return t == ThemeLight || t == ThemeDark || t == ThemeAuto
}

// ResolveTheme returns the colour scheme in effect: the client's own,
// else the user's, else ThemeAuto. "" means not set.
func ResolveTheme(userTheme, clientTheme string) string {
	switch {
	case clientTheme != "":
		return clientTheme
	case userTheme != "":
		return userTheme
	default:
		return ThemeAuto
	}
}

// SetUserTheme sets the user's colour scheme; "" removes it (inherit the
// default). Invalid values are ErrInvalidInput, unknown users ErrNotFound.
func (s *Service) SetUserTheme(ctx context.Context, userID, theme string) error {
	if theme != "" && !ValidTheme(theme) {
		return ErrInvalidInput
	}
	res, err := s.db.ExecContext(ctx, `UPDATE users SET theme = NULLIF(?, '') WHERE id = ?`, theme, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
