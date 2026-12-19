package controller

import (
	"errors"
	"net/http"
	"strconv"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

const loginPasswordBusyRetryAfterSeconds int64 = 1

var errLoginPasswordConcurrencyBusy = errors.New("login password verification concurrency limit reached")

// loginPasswordConcurrencyLimiter is a process-local, per-instance limiter for
// login password verification. A limit of 0 (or negative) means unlimited.
type loginPasswordConcurrencyLimiter struct {
	mu       sync.Mutex
	inFlight int
}

func (l *loginPasswordConcurrencyLimiter) tryAcquire(limit int) (func(), bool) {
	if limit <= 0 {
		return func() {}, true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight >= limit {
		return nil, false
	}
	l.inFlight++
	var once sync.Once
	release := func() {
		once.Do(func() {
			l.mu.Lock()
			l.inFlight--
			l.mu.Unlock()
		})
	}
	return release, true
}

var loginPasswordConcurrency loginPasswordConcurrencyLimiter

// loginPasswordVerifyUser is replaceable in tests to simulate slow or panicking
// password verification.
var loginPasswordVerifyUser = func(user *model.User) error {
	return user.ValidateAndFill()
}

func currentLoginPasswordConcurrencyLimit() int {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.LoginPasswordConcurrencyLimit
}

func verifyLoginPasswordWithLimit(user *model.User) error {
	limit := currentLoginPasswordConcurrencyLimit()
	release, ok := loginPasswordConcurrency.tryAcquire(limit)
	if !ok {
		return errLoginPasswordConcurrencyBusy
	}
	defer release()
	return loginPasswordVerifyUser(user)
}

func writeLoginPasswordConcurrencyLimited(c *gin.Context) {
	c.Header("Retry-After", strconv.FormatInt(loginPasswordBusyRetryAfterSeconds, 10))
	common.ApiErrorStatus(c, http.StatusTooManyRequests, common.NewMessage("Too many concurrent login password verifications, please retry later"))
	c.Abort()
}
