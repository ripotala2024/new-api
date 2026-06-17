package model

import "errors"

// Common errors
var (
	ErrDatabase = errors.New("database error")
)

// Quota errors
var (
	// ErrInsufficientQuota is returned by DecreaseUserQuotaAtomic when the user's
	// remaining quota is less than the requested deduction amount.
	ErrInsufficientQuota = errors.New("用户额度不足")
)

// User auth errors
var (
	ErrInvalidCredentials   = errors.New("invalid credentials")
	ErrUserEmptyCredentials = errors.New("empty credentials")
)

// Token auth errors
var (
	ErrTokenNotProvided = errors.New("token not provided")
	ErrTokenInvalid     = errors.New("token invalid")
)

// Redemption errors
var ErrRedeemFailed = errors.New("redeem.failed")

// 2FA errors
var ErrTwoFANotEnabled = errors.New("2fa not enabled")
