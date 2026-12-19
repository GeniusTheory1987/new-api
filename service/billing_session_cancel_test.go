package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestNewBillingSessionSubscriptionEligibilityStopsWhenRequestCanceled(t *testing.T) {
	truncate(t)
	const userID = 8871
	seedUser(t, userID, 0)
	seedSubscription(t, 88001, userID, 100000, 0)

	sqlDB, err := model.DB.DB()
	require.NoError(t, err)
	require.Equal(t, 1, sqlDB.Stats().MaxOpenConnections)

	// Occupy the sole database connection so the subscription eligibility
	// query is forced to wait for a connection.
	held := model.DB.Begin()
	require.NoError(t, held.Error)
	released := false
	release := func() {
		if !released {
			released = true
			_ = held.Rollback().Error
		}
	}
	defer release()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil).WithContext(ctx)
	info := &relaycommon.RelayInfo{
		UserId:      userID,
		UserSetting: dto.UserSetting{BillingPreference: "subscription_first"},
		RequestId:   "cancel-eligibility-req",
	}

	waitBefore := sqlDB.Stats().WaitCount
	done := make(chan error, 1)
	go func() {
		_, apiErr := NewBillingSession(c, info, 1000)
		if apiErr == nil {
			done <- nil
			return
		}
		done <- apiErr
	}()

	deadline := time.Now().Add(2 * time.Second)
	for sqlDB.Stats().WaitCount <= waitBefore && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	require.Greater(t, sqlDB.Stats().WaitCount, waitBefore, "eligibility query should be waiting for the held connection")

	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
		require.True(t, errors.Is(err, context.Canceled), "expected context.Canceled, got %v", err)
	case <-time.After(1 * time.Second):
		release()
		t.Fatal("NewBillingSession stayed blocked after the request context was canceled")
	}
}
