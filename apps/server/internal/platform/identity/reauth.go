package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

const (
	maxSecondFactorAttempts    = 5
	secondFactorAttemptsWindow = 15 * time.Minute
)

var (
	errVerificationRequired = errors.New("verification required")
	errSecondFactorLimited  = errors.New("验证失败次数过多，请 15 分钟后再试")
	errTOTPReused           = errors.New("这个验证码已经用过，请等验证器显示新的验证码")
)

type reauthProof struct{ TOTP, RecoveryCode, EmailCode, Password string }

// verifyReauth asks for the strongest factor in methods: the authenticator (or
// a recovery code), else an email code, else the password. The web UI picks
// the same one (code-field.tsx reauthMethod), so a weaker proof is refused.
func (s *Service) verifyReauth(ctx context.Context, userID string, methods []string, proof reauthProof) error {
	switch {
	case methodsIncludes(methods, "totp"):
		if proof.TOTP == "" && proof.RecoveryCode == "" {
			return errVerificationRequired
		}
		return s.limitSecondFactor(ctx, "session", userID, func() error {
			return s.verifySecondFactor(ctx, userID, proof.TOTP, proof.RecoveryCode)
		})
	case methodsIncludes(methods, "email"):
		if proof.EmailCode == "" {
			return errVerificationRequired
		}
		return s.limitSecondFactor(ctx, "session", userID, func() error {
			return s.verifyChallengeEmailCode(ctx, userID, proof.EmailCode)
		})
	default:
		if proof.Password == "" {
			return errVerificationRequired
		}
		return s.limitSecondFactor(ctx, "session", userID, func() error {
			if !s.verifyUserPassword(ctx, userID, proof.Password) {
				return errors.New("current password is incorrect")
			}
			return nil
		})
	}
}

// limitSecondFactor caps verification attempts per user and scope ("login" or
// "session"; separate so someone who knows the password cannot lock the user
// out of their own settings). The attempt is counted before checking, so
// parallel guesses cannot exceed the cap; a success clears the counter.
func (s *Service) limitSecondFactor(ctx context.Context, scope, userID string, check func() error) error {
	key := secondFactorAttemptKey(scope, userID)
	now := s.deps.Clock().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	var count int
	if err := s.gdb(ctx).Raw(`INSERT INTO auth_login_failures(key_hash,count,reset_at,updated_at) VALUES(?,1,?,?) ON CONFLICT(key_hash) DO UPDATE SET count=CASE WHEN auth_login_failures.reset_at<=excluded.updated_at THEN 1 ELSE auth_login_failures.count+1 END,reset_at=CASE WHEN auth_login_failures.reset_at<=excluded.updated_at THEN excluded.reset_at ELSE auth_login_failures.reset_at END,updated_at=excluded.updated_at RETURNING count`, key, now.Add(secondFactorAttemptsWindow).Format(time.RFC3339Nano), nowStr).Scan(&count).Error; err != nil {
		return errors.New("verification temporarily unavailable")
	}
	if count > maxSecondFactorAttempts {
		return errSecondFactorLimited
	}
	if err := check(); err != nil {
		return err
	}
	_ = s.gdb(ctx).Where("key_hash = ?", key).Delete(&models.AuthLoginFailure{}).Error
	return nil
}

func secondFactorAttemptKey(scope, userID string) string {
	h := sha256.Sum256([]byte("second-factor|" + scope + "|" + userID))
	return hex.EncodeToString(h[:])
}

func writeReauthError(w http.ResponseWriter, err error) {
	if errors.Is(err, errSecondFactorLimited) {
		httpx.Error(w, 429, err.Error())
		return
	}
	httpx.Error(w, 400, err.Error())
}
