package authn

import (
	"context"
	"errors"
	"time"

	"github.com/avalokhq/avalok/internal/model"
	"github.com/avalokhq/avalok/internal/store"
)

// Local users: invites, password resets and the authenticator-app second factor.
//
// Onboarding works without email: an admin creates the user and copies a one-time link
// (/invite/<token>) to them. Tokens are random, stored hashed, single use and short-lived.

const (
	invitePrefix = "avi_"
	resetPrefix  = "avr_"
	mfaPrefix    = "avm_"

	// InviteTTL is how long an invite link works; ResetTTL a password reset link.
	InviteTTL = 7 * 24 * time.Hour
	ResetTTL  = 24 * time.Hour
	// mfaTTL is how long a user has to enter the code after their password.
	mfaTTL = 10 * time.Minute

	recoveryCodeCount = 10
	totpIssuer        = "Avalok"
)

var (
	ErrTokenInvalid    = errors.New("this link has expired or was already used")
	ErrMFANotPending   = errors.New("start setting up two-factor authentication first")
	ErrMFANotEnabled   = errors.New("two-factor authentication is not on")
	ErrMFAAlreadyOn    = errors.New("two-factor authentication is already on")
	ErrNoLocalPassword = errors.New("this account has no local password")
)

func tokenPrefix(purpose string) string {
	switch purpose {
	case store.TokenInvite:
		return invitePrefix
	case store.TokenReset:
		return resetPrefix
	}
	return mfaPrefix
}

// IssueUserToken creates a one-time token (replacing older ones of the purpose) and returns
// its plaintext, shown once.
func (s *Service) IssueUserToken(ctx context.Context, userID, purpose, createdBy string) (string, time.Time, error) {
	ttl := mfaTTL
	switch purpose {
	case store.TokenInvite:
		ttl = InviteTTL
	case store.TokenReset:
		ttl = ResetTTL
	}
	plain, hash := NewToken(tokenPrefix(purpose))
	exp, err := s.st.CreateUserToken(ctx, userID, purpose, hash, ttl, createdBy)
	return plain, exp, err
}

func (s *Service) tokenUser(ctx context.Context, purpose, token string) (*model.User, time.Time, error) {
	if token == "" {
		return nil, time.Time{}, ErrTokenInvalid
	}
	userID, exp, err := s.st.PeekUserToken(ctx, HashToken(token), purpose)
	if errors.Is(err, store.ErrNotFound) {
		return nil, time.Time{}, ErrTokenInvalid
	} else if err != nil {
		return nil, time.Time{}, err
	}
	u, err := s.st.GetUser(ctx, userID)
	if err != nil {
		return nil, time.Time{}, err
	}
	if u.Disabled {
		return nil, time.Time{}, ErrDisabled
	}
	return u, exp, nil
}

// PeekPasswordToken returns the user an invite or reset link is for, without using it.
func (s *Service) PeekPasswordToken(ctx context.Context, purpose, token string) (*model.User, time.Time, error) {
	return s.tokenUser(ctx, purpose, token)
}

// CompletePasswordToken uses an invite or reset link to set the user's password. The user's
// other sessions end and any lockout is cleared.
func (s *Service) CompletePasswordToken(ctx context.Context, purpose, token, password string) (*model.User, error) {
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	u, _, err := s.tokenUser(ctx, purpose, token)
	if err != nil {
		return nil, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	if _, err := s.st.TakeUserToken(ctx, HashToken(token), purpose); err != nil {
		return nil, ErrTokenInvalid // used concurrently
	}
	if err := s.st.SetPassword(ctx, u.ID, hash, false, true); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrNoLocalPassword
		}
		return nil, err
	}
	// An invite also stands in for a reset and vice versa: drop both.
	_ = s.st.DeleteUserTokens(ctx, u.ID, store.TokenInvite)
	_ = s.st.DeleteUserTokens(ctx, u.ID, store.TokenReset)
	return s.st.GetUser(ctx, u.ID)
}

// SetTemporaryPassword gives a local user a generated password they must change at first
// sign-in, ending their sessions. Returns the password (shown once).
func (s *Service) SetTemporaryPassword(ctx context.Context, userID string) (string, error) {
	password := GeneratePassword()
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	if err := s.st.SetPassword(ctx, userID, hash, true, true); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", ErrNoLocalPassword
		}
		return "", err
	}
	_ = s.st.DeleteUserTokens(ctx, userID, store.TokenInvite)
	_ = s.st.DeleteUserTokens(ctx, userID, store.TokenReset)
	return password, nil
}

// ---- sign-in steps ----

// LoginStep is what a local sign-in needs after the password.
type LoginStep string

const (
	StepDone     LoginStep = ""          // start the session
	StepMFA      LoginStep = "mfa"       // enter the authenticator code
	StepMFASetup LoginStep = "mfa_setup" // the role requires 2FA: set it up now
)

// NextStep decides what follows a correct password. For StepMFA and StepMFASetup it returns a
// short-lived token that stands for "password checked" in the next request.
func (s *Service) NextStep(ctx context.Context, u *model.User) (LoginStep, string, error) {
	var purpose string
	var step LoginStep
	switch {
	case u.MFAEnabled:
		purpose, step = store.TokenMFA, StepMFA
	case s.Security(ctx).MFARequired(u.Role):
		purpose, step = store.TokenMFASetup, StepMFASetup
	default:
		return StepDone, "", nil
	}
	tok, _, err := s.IssueUserToken(ctx, u.ID, purpose, "")
	return step, tok, err
}

// CompleteLogin records a successful sign-in (clears failures, stamps the time).
func (s *Service) CompleteLogin(ctx context.Context, userID string) {
	_ = s.st.ResetLoginFailures(ctx, userID)
	_ = s.st.TouchLogin(ctx, userID)
}

// VerifyMFALogin checks the second factor of a sign-in. Wrong codes count toward the same
// lockout as wrong passwords.
func (s *Service) VerifyMFALogin(ctx context.Context, token, code string) (*model.User, bool, error) {
	u, _, err := s.tokenUser(ctx, store.TokenMFA, token)
	if err != nil {
		return nil, false, err
	}
	if cred, err := s.st.GetLocalCredentialByUser(ctx, u.ID); err == nil && cred.LockedUntil != nil && cred.LockedUntil.After(time.Now()) {
		_ = s.st.DeleteUserTokens(ctx, u.ID, store.TokenMFA)
		return nil, false, ErrLocked
	}
	recovery, err := s.checkSecondFactor(ctx, u.ID, code)
	if err != nil {
		if errors.Is(err, ErrBadMFACode) {
			if rerr := s.st.RecordLoginFailure(ctx, u.ID, maxLoginFailures, lockoutDuration); rerr != nil {
				s.log.Error("record login failure", "error", rerr)
			}
		}
		return u, false, err
	}
	if _, err := s.st.TakeUserToken(ctx, HashToken(token), store.TokenMFA); err != nil {
		return nil, false, ErrTokenInvalid
	}
	return u, recovery, nil
}

// checkSecondFactor accepts a current authenticator code (each code once) or an unused
// recovery code. recovery reports which one was used.
func (s *Service) checkSecondFactor(ctx context.Context, userID, code string) (recovery bool, err error) {
	m, err := s.st.GetMFA(ctx, userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && m.EnabledAt == nil) {
		return false, ErrMFANotEnabled
	} else if err != nil {
		return false, err
	}
	secret, err := s.box.Decrypt(m.Secret, mfaAAD(userID))
	if err != nil {
		return false, err
	}
	if step, ok := verifyTOTP(string(secret), code, time.Now()); ok {
		fresh, err := s.st.UseMFAStep(ctx, userID, step)
		if err != nil {
			return false, err
		}
		if !fresh {
			return false, ErrBadMFACode // replayed code
		}
		return false, nil
	}
	if len(normalizeCode(code)) > totpDigits {
		used, err := s.st.UseRecoveryCode(ctx, userID, hashRecoveryCode(code))
		if err != nil {
			return false, err
		}
		if used {
			return true, nil
		}
	}
	return false, ErrBadMFACode
}

// VerifySecondFactor checks a code for a sensitive action by a signed-in user.
func (s *Service) VerifySecondFactor(ctx context.Context, userID, code string) error {
	_, err := s.checkSecondFactor(ctx, userID, code)
	return err
}

// VerifyCurrentPassword checks a signed-in local user's password (re-authentication).
func (s *Service) VerifyCurrentPassword(ctx context.Context, userID, password string) error {
	cred, err := s.st.GetLocalCredentialByUser(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNoLocalPassword
	} else if err != nil {
		return err
	}
	if cred.PasswordHash == "" || !VerifyPassword(password, cred.PasswordHash) {
		return ErrBadCredentials
	}
	return nil
}

// ---- authenticator setup ----

// MFASetup is shown while setting up an authenticator app.
type MFASetup struct {
	Secret string `json:"secret"`  // for manual entry
	URI    string `json:"uri"`     // otpauth:// URI
	QRCode string `json:"qr_code"` // PNG data URI of URI
}

func mfaAAD(userID string) []byte { return []byte("user_mfa:" + userID) }

// StartMFASetup creates a new pending secret for u (replacing an unconfirmed one).
func (s *Service) StartMFASetup(ctx context.Context, u *model.User) (*MFASetup, error) {
	if u.MFAEnabled {
		return nil, ErrMFAAlreadyOn
	}
	secret := newTOTPSecret()
	enc, err := s.box.Encrypt([]byte(secret), mfaAAD(u.ID))
	if err != nil {
		return nil, err
	}
	if err := s.st.PutPendingMFA(ctx, u.ID, enc); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, ErrMFAAlreadyOn
		}
		return nil, err
	}
	account := u.Email
	if account == "" {
		account = u.Username
	}
	uri := otpauthURI(totpIssuer, account, secret)
	qr, err := qrDataURI(uri)
	if err != nil {
		return nil, err
	}
	return &MFASetup{Secret: secret, URI: uri, QRCode: qr}, nil
}

// ConfirmMFASetup turns the second factor on when code matches the pending secret, and
// returns the recovery codes (shown once).
func (s *Service) ConfirmMFASetup(ctx context.Context, userID, code string) ([]string, error) {
	m, err := s.st.GetMFA(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrMFANotPending
	} else if err != nil {
		return nil, err
	}
	if m.EnabledAt != nil {
		return nil, ErrMFAAlreadyOn
	}
	secret, err := s.box.Decrypt(m.Secret, mfaAAD(userID))
	if err != nil {
		return nil, err
	}
	step, ok := verifyTOTP(string(secret), code, time.Now())
	if !ok {
		return nil, ErrBadMFACode
	}
	codes := newRecoveryCodes(recoveryCodeCount)
	hashes := make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = hashRecoveryCode(c)
	}
	if err := s.st.EnableMFA(ctx, userID, step, hashes); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrMFANotPending
		}
		return nil, err
	}
	return codes, nil
}

// SetupTokenUser returns the user of a "set up 2FA to finish signing in" token.
func (s *Service) SetupTokenUser(ctx context.Context, token string) (*model.User, error) {
	u, _, err := s.tokenUser(ctx, store.TokenMFASetup, token)
	return u, err
}

// FinishSetupToken uses up the setup token once 2FA is on.
func (s *Service) FinishSetupToken(ctx context.Context, token string) error {
	if _, err := s.st.TakeUserToken(ctx, HashToken(token), store.TokenMFASetup); err != nil {
		return ErrTokenInvalid
	}
	return nil
}

// DisableMFA turns the second factor off (the user, or an admin resetting it).
func (s *Service) DisableMFA(ctx context.Context, userID string) error {
	return s.st.DeleteMFA(ctx, userID)
}

// RegenerateRecoveryCodes replaces the recovery codes (shown once).
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, userID string) ([]string, error) {
	m, err := s.st.GetMFA(ctx, userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && m.EnabledAt == nil) {
		return nil, ErrMFANotEnabled
	} else if err != nil {
		return nil, err
	}
	codes := newRecoveryCodes(recoveryCodeCount)
	hashes := make([]string, len(codes))
	for i, c := range codes {
		hashes[i] = hashRecoveryCode(c)
	}
	return codes, s.st.ReplaceRecoveryCodes(ctx, userID, hashes)
}

// RecoveryCodesLeft counts unused recovery codes.
func (s *Service) RecoveryCodesLeft(ctx context.Context, userID string) (int, error) {
	return s.st.RecoveryCodesLeft(ctx, userID)
}

// ResetMFAByUsername turns 2FA off for a local login (CLI recovery).
func (s *Service) ResetMFAByUsername(ctx context.Context, login string) (*model.User, error) {
	cred, err := s.st.FindLocalCredential(ctx, login)
	if err != nil {
		return nil, err
	}
	if err := s.st.DeleteMFA(ctx, cred.UserID); err != nil {
		return nil, err
	}
	if err := s.st.ResetLoginFailures(ctx, cred.UserID); err != nil {
		return nil, err
	}
	return s.st.GetUser(ctx, cred.UserID)
}
