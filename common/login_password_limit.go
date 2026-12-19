package common

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// LoginPasswordConcurrencyLimitEnv configures the per-instance maximum number
// of concurrent login password verification (hash) operations.
// An empty value or 0 means unlimited.
const LoginPasswordConcurrencyLimitEnv = "LOGIN_PASSWORD_CONCURRENCY_LIMIT"

// LoginPasswordConcurrencyLimitOption is the system option key for the same
// per-instance limit. Values must be non-negative integers; 0 is unlimited.
const LoginPasswordConcurrencyLimitOption = "LoginPasswordConcurrencyLimit"

// ParseLoginPasswordConcurrencyLimit parses a non-negative integer limit.
// An empty value is treated as 0 (unlimited).
func ParseLoginPasswordConcurrencyLimit(value string) (int, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return 0, nil
	}
	limit, err := strconv.Atoi(trimmed)
	if err != nil || limit < 0 {
		return 0, fmt.Errorf("login password concurrency limit must be a non-negative integer")
	}
	return limit, nil
}

func loginPasswordConcurrencyLimitFromEnv() int {
	limit, err := ParseLoginPasswordConcurrencyLimit(os.Getenv(LoginPasswordConcurrencyLimitEnv))
	if err != nil {
		return 0
	}
	return limit
}
