package controller

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupLoginPasswordConcurrencyTest(t *testing.T, limit int) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previousLimit := common.LoginPasswordConcurrencyLimit
	previousMap := common.OptionMap
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	common.LoginPasswordConcurrencyLimit = limit
	common.OptionMapRWMutex.Unlock()
	previousVerify := loginPasswordVerifyUser
	loginPasswordConcurrency = loginPasswordConcurrencyLimiter{}
	t.Cleanup(func() {
		loginPasswordVerifyUser = previousVerify
		loginPasswordConcurrency = loginPasswordConcurrencyLimiter{}
		common.OptionMapRWMutex.Lock()
		common.LoginPasswordConcurrencyLimit = previousLimit
		common.OptionMap = previousMap
		common.OptionMapRWMutex.Unlock()
	})
}

func newLoginPasswordTestRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.POST("/api/user/login", Login)
	return router
}

func performLoginPasswordRequest(router *gin.Engine, remoteIP string) *httptest.ResponseRecorder {
	body, err := common.Marshal(LoginRequest{Username: "alice", Password: "secret"})
	if err != nil {
		panic(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/user/login", strings.NewReader(string(body)))
	request.RemoteAddr = remoteIP + ":43210"
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func TestLoginRejectsExcessPasswordVerificationWith429(t *testing.T) {
	setupLoginPasswordConcurrencyTest(t, 2)
	router := newLoginPasswordTestRouter()

	started := make(chan struct{}, 2)
	unblock := make(chan struct{})
	var calls atomic.Int32
	loginPasswordVerifyUser = func(user *model.User) error {
		calls.Add(1)
		started <- struct{}{}
		<-unblock
		return errors.New("invalid")
	}

	var wg sync.WaitGroup
	for _, ip := range []string{"203.0.113.1", "203.0.113.2"} {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			response := performLoginPasswordRequest(router, ip)
			assert.NotEqual(t, http.StatusTooManyRequests, response.Code)
		}(ip)
	}
	<-started
	<-started

	// A third login from another IP must be rejected before the hash/verification
	// function runs while the two slots are occupied.
	third := performLoginPasswordRequest(router, "203.0.113.3")
	require.Equal(t, http.StatusTooManyRequests, third.Code)
	retryAfter := third.Header().Get("Retry-After")
	require.NotEmpty(t, retryAfter)
	retryAfterSeconds, err := strconv.Atoi(retryAfter)
	require.NoError(t, err)
	assert.Positive(t, retryAfterSeconds)
	assert.EqualValues(t, 2, calls.Load(), "third login must not run password verification")
	var payload struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(third.Body.Bytes(), &payload))
	assert.False(t, payload.Success)

	close(unblock)
	wg.Wait()

	// Once the in-flight checks finish, their slots are released and a new
	// attempt reaches password verification again.
	loginPasswordVerifyUser = func(user *model.User) error {
		calls.Add(1)
		return errors.New("invalid")
	}
	fourth := performLoginPasswordRequest(router, "203.0.113.4")
	assert.NotEqual(t, http.StatusTooManyRequests, fourth.Code)
	assert.EqualValues(t, 3, calls.Load())
}

func TestLoginReleasesPasswordVerificationSlotAfterPanic(t *testing.T) {
	setupLoginPasswordConcurrencyTest(t, 1)
	router := newLoginPasswordTestRouter()

	var calls atomic.Int32
	loginPasswordVerifyUser = func(user *model.User) error {
		calls.Add(1)
		panic("verification panic")
	}
	assert.Panics(t, func() {
		performLoginPasswordRequest(router, "203.0.113.10")
	})
	assert.EqualValues(t, 1, calls.Load())

	loginPasswordVerifyUser = func(user *model.User) error {
		calls.Add(1)
		return errors.New("invalid")
	}
	response := performLoginPasswordRequest(router, "203.0.113.11")
	assert.NotEqual(t, http.StatusTooManyRequests, response.Code)
	assert.EqualValues(t, 2, calls.Load())
}

func TestLoginPasswordVerificationUnlimitedWhenLimitIsZero(t *testing.T) {
	setupLoginPasswordConcurrencyTest(t, 0)
	router := newLoginPasswordTestRouter()

	started := make(chan struct{}, 3)
	unblock := make(chan struct{})
	var calls atomic.Int32
	loginPasswordVerifyUser = func(user *model.User) error {
		calls.Add(1)
		started <- struct{}{}
		<-unblock
		return errors.New("invalid")
	}

	var wg sync.WaitGroup
	for _, ip := range []string{"203.0.113.20", "203.0.113.21", "203.0.113.22"} {
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			response := performLoginPasswordRequest(router, ip)
			assert.NotEqual(t, http.StatusTooManyRequests, response.Code)
		}(ip)
	}
	for range 3 {
		<-started
	}
	assert.EqualValues(t, 3, calls.Load())
	close(unblock)
	wg.Wait()
}

func TestUpdateOptionRejectsInvalidLoginPasswordConcurrencyLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, value := range []string{"-1", "abc", "1.5"} {
		response := httptest.NewRecorder()
		context, _ := gin.CreateTestContext(response)
		context.Request = httptest.NewRequest(
			http.MethodPut,
			"/api/option/",
			strings.NewReader(`{"key":"LoginPasswordConcurrencyLimit","value":"`+value+`"}`),
		)
		UpdateOption(context)
		var payload struct {
			Success bool   `json:"success"`
			Message string `json:"message"`
		}
		require.NoError(t, common.Unmarshal(response.Body.Bytes(), &payload))
		assert.False(t, payload.Success, value)
		assert.Contains(t, payload.Message, "non-negative integer", value)
	}
}
