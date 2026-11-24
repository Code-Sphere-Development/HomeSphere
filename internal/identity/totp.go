package identity

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"

	"smarthome/internal/ids"
	"smarthome/internal/store"
)

// TOTP parameters: RFC 6238 with SHA-1, 6 digits, 30 s steps; a code of
// the previous or next step is accepted too.
const (
	TOTPIssuer    = "HomeSphere"
	totpPeriod    = 30
	totpSkew      = 1
	totpDigits    = otp.DigitsSix
	totpAlgorithm = otp.AlgorithmSHA1
)

// Recovery codes: recoveryCodeCount codes of the form "xxxx-xxxx" over an
// alphabet without ambiguous characters (Crockford base32, lower case),
// that is 40 random bits each. They are stored as Argon2id hashes with
// lighter parameters than passwords (OWASP minimum): the codes are random,
// not chosen by people, and all codes of a user are checked per attempt.
const (
	recoveryCodeCount    = 10
	recoveryAlphabet     = "0123456789abcdefghjkmnpqrstvwxyz"
	recoveryArgonMemory  = 19 * 1024 // KiB
	recoveryArgonTime    = 2
	recoveryArgonThreads = 1
)

// Errors of two-factor authentication.
var (
	ErrInvalidCode     = errors.New("identity: invalid code")
	ErrTOTPNotEnrolled = errors.New("identity: two-factor authentication not set up")
	ErrTOTPNotPending  = errors.New("identity: no two-factor enrollment in progress")
	// ErrTOTPAlreadyEnrolled: replacing a TOTP setup needs the current
	// factor (a code or a recovery code).
	ErrTOTPAlreadyEnrolled = errors.New("identity: two-factor authentication already set up")
	errNoSecretBox         = errors.New("identity: secret box not configured")
)

// TOTPEnrollment is a started enrollment: the secret to enter into an
// authenticator app, also as otpauth:// URL (QR code).
type TOTPEnrollment struct {
	Secret, URL string
}

// MFAStatus describes a user's two-factor state: Enrolled once a TOTP
// secret is confirmed; Required for members of a role with require_2fa and,
// if SettingRequireAdmin2FA is on, for administrators.
type MFAStatus struct {
	Enrolled, Required bool
}

// MFAStatus returns the user's two-factor state.
func (s *Service) MFAStatus(ctx context.Context, userID string) (MFAStatus, error) {
	var enrolled, required, admin int
	err := s.db.QueryRowContext(ctx, `SELECT u.totp_secret <> '', u.is_admin <> 0, EXISTS (
			SELECT 1 FROM user_roles ur JOIN roles r ON r.id = ur.role_id
			WHERE ur.user_id = u.id AND r.require_2fa <> 0)
		FROM users u WHERE u.id = ?`, userID).Scan(&enrolled, &admin, &required)
	if errors.Is(err, sql.ErrNoRows) {
		return MFAStatus{}, ErrNotFound
	}
	if err != nil {
		return MFAStatus{}, err
	}
	st := MFAStatus{Enrolled: enrolled != 0, Required: required != 0}
	if admin != 0 && !st.Required {
		if st.Required, err = s.adminMFARequired(ctx); err != nil {
			return MFAStatus{}, err
		}
	}
	return st, nil
}

// mfaEnrolled reports whether the user has a confirmed second factor. Unlike
// MFAStatus it does not read SettingRequireAdmin2FA, so an unreadable
// setting does not keep an administrator from (re)enrolling.
func (s *Service) mfaEnrolled(ctx context.Context, userID string) (bool, error) {
	var enrolled bool
	err := s.db.QueryRowContext(ctx, `SELECT totp_secret <> '' FROM users WHERE id = ?`, userID).Scan(&enrolled)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ErrNotFound
	}
	return enrolled, err
}

// adminMFARequired reads SettingRequireAdmin2FA (off without settings). A
// read error is returned, never taken as "off": the caller fails closed.
func (s *Service) adminMFARequired(ctx context.Context) (bool, error) {
	if s.settings == nil {
		return false, nil
	}
	on, err := s.settings.GetBool(ctx, SettingRequireAdmin2FA)
	if err != nil {
		return false, fmt.Errorf("identity: read %s: %w", SettingRequireAdmin2FA, err)
	}
	return on, nil
}

// AdminsWithoutMFA returns the active administrators (people, not
// disabled) without a confirmed second factor, sorted by display name, then
// username (health check admin_without_2fa). Role IDs are not loaded.
func (s *Service) AdminsWithoutMFA(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userCols+` FROM users
		WHERE is_admin <> 0 AND disabled = 0 AND kind = ? AND totp_secret = ''
		ORDER BY display_name COLLATE NOCASE, username`, KindPerson)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// BeginTOTP creates a new TOTP secret for the user and keeps it, sealed,
// as pending until ConfirmTOTP. An existing confirmed secret stays valid
// until then. If the user is already enrolled, the current factor must be
// given (code or recoveryCode, checked like VerifyMFA, counting toward the
// lockout): otherwise ErrTOTPAlreadyEnrolled. A taken-over session alone
// cannot replace the second factor.
func (s *Service) BeginTOTP(ctx context.Context, userID, code, recoveryCode string) (TOTPEnrollment, error) {
	if s.box == nil {
		return TOTPEnrollment{}, errNoSecretBox
	}
	u, err := s.GetUser(ctx, userID)
	if err != nil {
		return TOTPEnrollment{}, err
	}
	enrolled, err := s.mfaEnrolled(ctx, userID)
	if err != nil {
		return TOTPEnrollment{}, err
	}
	if enrolled {
		if code == "" && recoveryCode == "" {
			return TOTPEnrollment{}, ErrTOTPAlreadyEnrolled
		}
		if err := s.VerifyMFA(ctx, userID, code, recoveryCode, ClientProof{}); err != nil {
			return TOTPEnrollment{}, err
		}
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: TOTPIssuer, AccountName: u.Username,
		Period: totpPeriod, Digits: totpDigits, Algorithm: totpAlgorithm})
	if err != nil {
		return TOTPEnrollment{}, err
	}
	sealed, err := s.box.Seal([]byte(key.Secret()))
	if err != nil {
		return TOTPEnrollment{}, err
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE users SET totp_pending = ? WHERE id = ?`, sealed, userID); err != nil {
		return TOTPEnrollment{}, err
	}
	return TOTPEnrollment{Secret: key.Secret(), URL: key.URL()}, nil
}

// ConfirmTOTP completes an enrollment with a code of the pending secret:
// the secret becomes the user's, and a new set of recovery codes replaces
// any old one. The trust of all the user's clients is withdrawn. It
// returns the recovery codes (shown once).
func (s *Service) ConfirmTOTP(ctx context.Context, userID, code string) ([]string, error) {
	if s.box == nil {
		return nil, errNoSecretBox
	}
	var pending string
	err := s.db.QueryRowContext(ctx, `SELECT totp_pending FROM users WHERE id = ?`, userID).Scan(&pending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if pending == "" {
		return nil, ErrTOTPNotPending
	}
	secret, err := s.box.Open(pending)
	if err != nil {
		return nil, err
	}
	step, ok := matchTOTP(string(secret), code, s.now(), 0)
	if !ok {
		return nil, ErrInvalidCode
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	err = s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret = totp_pending, totp_pending = '', totp_last_step = ?
			WHERE id = ? AND totp_pending = ?`, step, userID, pending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrTOTPNotPending // replaced or confirmed concurrently
		}
		// Trust earned without (or with the old) second factor ends.
		if err := resetClientTrust(ctx, tx, userID); err != nil {
			return err
		}
		return s.replaceRecoveryCodes(ctx, tx, userID, hashes)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// VerifyMFA checks the second factor of a login: a TOTP code, or else a
// recovery code (used up on success). While the account is locked it
// fails with ErrAccountLocked; a wrong code yields ErrInvalidCode and
// counts toward the lockout (see RecordFailure, *LockoutTriggered).
// c is the client the attempt comes from (zero if none); a trusted
// client of the user is not blocked by the lock. A TOTP code is accepted
// at most once. A lock triggered by a parallel attempt during the check
// wins over a correct code, and then neither the TOTP step nor the
// recovery code is used up.
func (s *Service) VerifyMFA(ctx context.Context, userID, code, recoveryCode string, c ClientProof) error {
	if s.box == nil {
		return errNoSecretBox
	}
	var sealed string
	var lastStep int64
	err := s.db.QueryRowContext(ctx, `SELECT totp_secret, totp_last_step FROM users WHERE id = ?`, userID).Scan(&sealed, &lastStep)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if sealed == "" {
		return ErrTOTPNotEnrolled
	}
	if err := s.lockBlocks(ctx, userID, c); err != nil {
		return err
	}
	if recoveryCode != "" {
		id, err := s.matchRecoveryCode(ctx, userID, recoveryCode)
		s.verified()
		if err != nil {
			return err
		}
		if id != "" {
			if err := s.lockBlocks(ctx, userID, c); err != nil {
				return err
			}
			res, err := s.db.ExecContext(ctx, `UPDATE totp_recovery_codes SET used_at = ? WHERE id = ? AND used_at IS NULL`,
				store.FormatTime(s.now()), id)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				return nil
			} // 0: used concurrently
		}
		return s.failed(ctx, userID, FailureTOTP, c, ErrInvalidCode)
	}
	secret, err := s.box.Open(sealed)
	if err != nil {
		return err
	}
	step, ok := matchTOTP(string(secret), code, s.now(), lastStep)
	s.verified()
	if ok {
		if err := s.lockBlocks(ctx, userID, c); err != nil {
			return err
		}
		// Only a step after the last accepted one: concurrent use of the
		// same code succeeds once.
		res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, userID, step)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return nil
		}
	}
	return s.failed(ctx, userID, FailureTOTP, c, ErrInvalidCode)
}

// matchTOTP checks code against secret at now ± totpSkew steps, skipping
// steps up to lastStep (already used). It returns the matching step.
func matchTOTP(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != totpDigits.Length() {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for d := int64(-totpSkew); d <= totpSkew; d++ {
		step := cur + d
		if step <= lastStep {
			continue
		}
		want, err := totp.GenerateCodeCustom(secret, time.Unix(step*totpPeriod, 0),
			totp.ValidateOpts{Period: totpPeriod, Digits: totpDigits, Algorithm: totpAlgorithm})
		if err != nil {
			return 0, false
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// RegenerateRecoveryCodes replaces the user's recovery codes with a new
// set and returns it. The user must be enrolled.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	enrolled, err := s.mfaEnrolled(ctx, userID)
	if err != nil {
		return nil, err
	}
	if !enrolled {
		return nil, ErrTOTPNotEnrolled
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	if err := s.db.Tx(ctx, func(tx *sql.Tx) error { return s.replaceRecoveryCodes(ctx, tx, userID, hashes) }); err != nil {
		return nil, err
	}
	return codes, nil
}

// ResetTOTP removes the user's two-factor setup (secret, pending
// enrollment, recovery codes) and the trust of the user's clients, for an
// administrator helping a user who lost the device.
func (s *Service) ResetTOTP(ctx context.Context, userID string) error {
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE users SET totp_secret = '', totp_pending = '', totp_last_step = 0 WHERE id = ?`, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM totp_recovery_codes WHERE user_id = ?`, userID); err != nil {
			return err
		}
		return resetClientTrust(ctx, tx, userID)
	})
}

func (s *Service) replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, userID string, hashes []string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM totp_recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	now := store.FormatTime(s.now())
	for _, h := range hashes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO totp_recovery_codes(id, user_id, code_hash, created_at) VALUES (?,?,?,?)`,
			ids.New(), userID, h, now); err != nil {
			return err
		}
	}
	return nil
}

// newRecoveryCodes returns a fresh set of recovery codes and their hashes.
func newRecoveryCodes() ([]string, []string, error) {
	codes := make([]string, recoveryCodeCount)
	hashes := make([]string, recoveryCodeCount)
	raw := make([]byte, 8)
	for i := range codes {
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		var b strings.Builder
		for j, c := range raw {
			if j == 4 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[c&31]) // 256 is a multiple of 32: unbiased
		}
		codes[i] = b.String()
		h, err := hashArgon2id(codes[i], recoveryArgonMemory, recoveryArgonTime, recoveryArgonThreads)
		if err != nil {
			return nil, nil, err
		}
		hashes[i] = h
	}
	return codes, hashes, nil
}

// normalizeRecoveryCode brings user input into the form "xxxx-xxxx":
// case, spaces and dashes do not matter, and the letters Crockford base32
// leaves out are read as the digits they resemble.
func normalizeRecoveryCode(in string) (string, bool) {
	var b strings.Builder
	for _, r := range strings.ToLower(in) {
		switch r {
		case ' ', '-':
			continue
		case 'i', 'l':
			r = '1'
		case 'o':
			r = '0'
		}
		if !strings.ContainsRune(recoveryAlphabet, r) {
			return "", false
		}
		b.WriteRune(r)
	}
	c := b.String()
	if len(c) != 8 {
		return "", false
	}
	return c[:4] + "-" + c[4:], true
}

// matchRecoveryCode returns the ID of the user's unused recovery code
// matching input; "" if none matches.
func (s *Service) matchRecoveryCode(ctx context.Context, userID, input string) (string, error) {
	code, ok := normalizeRecoveryCode(input)
	if !ok {
		return "", nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, code_hash FROM totp_recovery_codes WHERE user_id = ? AND used_at IS NULL ORDER BY id`, userID)
	if err != nil {
		return "", err
	}
	type entry struct{ id, hash string }
	var list []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.id, &e.hash); err != nil {
			rows.Close()
			return "", err
		}
		list = append(list, e)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	rows.Close()
	for _, e := range list {
		if ok, err := VerifyPassword(e.hash, code); err == nil && ok {
			return e.id, nil
		}
	}
	return "", nil
}
