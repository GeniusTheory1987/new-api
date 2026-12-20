package service

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const issue38ID = 3801

const issue38SubscriptionTotal int64 = 1000

type issue38BillingCase struct {
	name          string
	preference    string
	remaining     int64
	wallet        int
	token         int
	allowOverflow bool
	noActiveSub   bool
	wantSource    string
	wantError     types.ErrorCode
}

// Reuse task_billing_test.go's TestMain, seed helpers and balance readers.
// Each case restores its extra subscription tables and cache before the next case.
func newIssue38BillingFixture(t *testing.T, tc issue38BillingCase) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	truncate(t)
	redisEnabled, batchEnabled := common.RedisEnabled, common.BatchUpdateEnabled
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	require.NoError(t, model.PurgeSubscriptionPlanCache())
	t.Cleanup(func() {
		require.NoError(t, model.DB.Where("user_id = ?", issue38ID).Delete(&model.SubscriptionPreConsumeRecord{}).Error)
		require.NoError(t, model.DB.Where("id = ?", issue38ID).Delete(&model.SubscriptionPlan{}).Error)
		require.NoError(t, model.PurgeSubscriptionPlanCache())
		common.RedisEnabled, common.BatchUpdateEnabled = redisEnabled, batchEnabled
	})
	seedUser(t, issue38ID, tc.wallet)
	seedToken(t, issue38ID, issue38ID, "issue38-token", tc.token)
	plan := &model.SubscriptionPlan{
		Id: issue38ID, Title: "Issue 38 / 订阅", TotalAmount: issue38SubscriptionTotal,
		AllowWalletOverflow: &tc.allowOverflow, QuotaResetPeriod: model.SubscriptionResetNever,
	}
	require.NoError(t, model.DB.Create(plan).Error)
	if !tc.noActiveSub {
		sub := &model.UserSubscription{
			Id: issue38ID, UserId: issue38ID, PlanId: plan.Id,
			AmountTotal: issue38SubscriptionTotal, AmountUsed: issue38SubscriptionTotal - tc.remaining,
			Status: "active", StartTime: time.Now().Add(-time.Hour).Unix(),
			EndTime: time.Now().Add(24 * time.Hour).Unix(), AllowWalletOverflow: tc.allowOverflow,
		}
		require.NoError(t, model.DB.Create(sub).Error)
	}
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	ctx.Set("token_quota", tc.token)
	info := &relaycommon.RelayInfo{
		UserId: issue38ID, TokenId: issue38ID, TokenKey: "issue38-token",
		RequestId: "issue38-request", OriginModelName: "issue38-model", ForcePreConsume: true,
	}
	info.UserSetting.BillingPreference = tc.preference
	return ctx, info
}

func assertIssue38Balances(t *testing.T, wallet, token, tokenUsed int, subscriptionUsed int64, hasSub bool) {
	t.Helper()
	assert.Equal(t, wallet, getUserQuota(t, issue38ID), "wallet quota")
	assert.Equal(t, token, getTokenRemainQuota(t, issue38ID), "token remaining quota")
	assert.Equal(t, tokenUsed, getTokenUsedQuota(t, issue38ID), "token used quota")
	if hasSub {
		assert.Equal(t, subscriptionUsed, getSubscriptionUsed(t, issue38ID), "subscription used quota")
	}
}

func assertIssue38PreConsumeRecord(t *testing.T, wantCount int64) {
	t.Helper()
	var records []model.SubscriptionPreConsumeRecord
	require.NoError(t, model.DB.Where("request_id = ?", "issue38-request").Find(&records).Error)
	require.Len(t, records, int(wantCount), "failed subscription attempts must not leave a reservation")
	if wantCount == 1 {
		assert.Equal(t, issue38ID, records[0].UserSubscriptionId)
		assert.Equal(t, int64(100), records[0].PreConsumed)
		assert.Equal(t, "consumed", records[0].Status)
	}
}

func TestBillingSessionIssue38(t *testing.T) {
	// TestMain already owns user_subscriptions. Only provision the additional
	// tables missing from its fixture, and remove only tables this test created.
	for _, table := range []any{&model.SubscriptionPlan{}, &model.SubscriptionPreConsumeRecord{}} {
		if !model.DB.Migrator().HasTable(table) {
			require.NoError(t, model.DB.AutoMigrate(table))
			t.Cleanup(func() { require.NoError(t, model.DB.Migrator().DropTable(table)) })
		}
	}

	cases := []issue38BillingCase{
		{name: "TC1_FallbackEntirePreConsume", preference: "subscription_first", remaining: 99, wallet: 200, token: 300, allowOverflow: true, wantSource: BillingSourceWallet},
		{name: "TC4_NoOverflow", preference: "subscription_first", remaining: 99, wallet: 200, token: 300, wantError: types.ErrorCodeInsufficientUserQuota},
		{name: "TC4_WalletInsufficientNoSplit", preference: "subscription_first", remaining: 99, wallet: 99, token: 300, allowOverflow: true, wantError: types.ErrorCodeInsufficientUserQuota},
		{name: "TC5_WalletFirst", preference: "wallet_first", remaining: 101, wallet: 200, token: 300, allowOverflow: true, wantSource: BillingSourceWallet},
		{name: "TC5_WalletFirstFallsBackToSubscription", preference: "wallet_first", remaining: 100, wallet: 99, token: 300, wantSource: BillingSourceSubscription},
		{name: "TC5_WalletOnly", preference: "wallet_only", remaining: 101, wallet: 200, token: 300, wantSource: BillingSourceWallet},
		{name: "TC5_WalletOnlyDoesNotUseSubscription", preference: "wallet_only", remaining: 101, wallet: 99, token: 300, allowOverflow: true, wantError: types.ErrorCodeInsufficientUserQuota},
		{name: "TC5_SubscriptionOnlyDoesNotOverflow", preference: "subscription_only", remaining: 99, wallet: 200, token: 300, allowOverflow: true, wantError: types.ErrorCodeInsufficientUserQuota},
		{name: "TC5_SubscriptionOnlySufficient", preference: "subscription_only", remaining: 100, wallet: 200, token: 300, wantSource: BillingSourceSubscription},
		{name: "TC6_SubscriptionExactBoundary", preference: "subscription_first", remaining: 100, wallet: 200, token: 300, allowOverflow: true, wantSource: BillingSourceSubscription},
		{name: "TC6_SubscriptionAboveBoundary", preference: "subscription_first", remaining: 101, wallet: 200, token: 300, allowOverflow: true, wantSource: BillingSourceSubscription},
		{name: "TC6_SubscriptionExhausted", preference: "subscription_first", remaining: 0, wallet: 200, token: 300, allowOverflow: true, wantSource: BillingSourceWallet},
		{name: "TC6_WalletExactBoundary", preference: "subscription_first", remaining: 99, wallet: 100, token: 300, allowOverflow: true, wantSource: BillingSourceWallet},
		{name: "TC6_WalletZero", preference: "subscription_first", remaining: 99, wallet: 0, token: 300, allowOverflow: true, wantError: types.ErrorCodeInsufficientUserQuota},
		{name: "TC6_TokenExactBoundaryRollback", preference: "subscription_first", remaining: 99, wallet: 200, token: 100, allowOverflow: true, wantSource: BillingSourceWallet},
		{name: "TC6_TokenInsufficient", preference: "subscription_first", remaining: 99, wallet: 200, token: 99, allowOverflow: true, wantError: types.ErrorCodePreConsumeTokenQuotaFailed},
		{name: "TC6_NoActiveSubscription", preference: "subscription_first", wallet: 200, token: 300, noActiveSub: true, wantSource: BillingSourceWallet},
		{name: "TC6_NoActiveSubscriptionWalletInsufficient", preference: "subscription_first", wallet: 99, token: 300, noActiveSub: true, wantError: types.ErrorCodeInsufficientUserQuota},
		{name: "TC6_SubscriptionOnlyNoActiveSubscription", preference: "subscription_only", wallet: 200, token: 300, noActiveSub: true, wantError: types.ErrorCodeInsufficientUserQuota},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, info := newIssue38BillingFixture(t, tc)
			session, apiErr := NewBillingSession(ctx, info, 100)
			initialUsed := issue38SubscriptionTotal - tc.remaining
			if tc.wantError != "" {
				require.NotNil(t, apiErr)
				assert.Equal(t, tc.wantError, apiErr.GetErrorCode())
				assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)
				assert.Nil(t, session)
				assertIssue38Balances(t, tc.wallet, tc.token, 0, initialUsed, !tc.noActiveSub)
				assertIssue38PreConsumeRecord(t, 0)
				assert.Zero(t, info.FinalPreConsumedQuota)
				return
			}
			require.Nil(t, apiErr)
			require.NotNil(t, session)
			assert.Equal(t, tc.wantSource, info.BillingSource)
			assert.Equal(t, 100, session.GetPreConsumedQuota())
			assert.Equal(t, 100, info.FinalPreConsumedQuota)
			assert.True(t, session.NeedsRefund())
			if tc.wantSource == BillingSourceWallet {
				assertIssue38Balances(t, tc.wallet-100, tc.token-100, 100, initialUsed, !tc.noActiveSub)
				assertIssue38PreConsumeRecord(t, 0)
				assert.Zero(t, info.SubscriptionId)
				assert.Zero(t, info.SubscriptionPreConsumed)
				assert.Zero(t, info.SubscriptionPostDelta)
			} else {
				assertIssue38Balances(t, tc.wallet, tc.token-100, 100, initialUsed+100, true)
				assertIssue38PreConsumeRecord(t, 1)
				assert.Equal(t, issue38ID, info.SubscriptionId)
				assert.Equal(t, int64(100), info.SubscriptionPreConsumed)
				assert.Equal(t, issue38SubscriptionTotal, info.SubscriptionAmountTotal)
				assert.Equal(t, initialUsed+100, info.SubscriptionAmountUsedAfterPreConsume)
				assert.Equal(t, issue38ID, info.SubscriptionPlanId)
				assert.Equal(t, "Issue 38 / 订阅", info.SubscriptionPlanTitle)
			}
			// Finalize synchronously so no refund goroutine can outlive the case.
			require.NoError(t, session.Settle(100))
		})
	}

	for _, actual := range []int{0, 80, 100, 120} {
		t.Run(fmt.Sprintf("TC2_SettleActual_%d", actual), func(t *testing.T) {
			ctx, info := newIssue38BillingFixture(t, issue38BillingCase{
				preference: "subscription_first", remaining: 99, wallet: 200, token: 300, allowOverflow: true,
			})
			session, apiErr := NewBillingSession(ctx, info, 100)
			require.Nil(t, apiErr)
			require.NotNil(t, session)
			require.Equal(t, BillingSourceWallet, info.BillingSource)
			assertIssue38Balances(t, 100, 200, 100, 901, true)
			require.NoError(t, session.Settle(actual))
			assertIssue38Balances(t, 200-actual, 300-actual, actual, 901, true)
			assert.False(t, session.NeedsRefund())
			// A repeated settlement (even a different estimate) and late refund
			// cannot alter an already committed charge.
			require.NoError(t, session.Settle(actual+1))
			session.Refund(ctx)
			assertIssue38Balances(t, 200-actual, 300-actual, actual, 901, true)
			assertIssue38PreConsumeRecord(t, 0)
			assert.Zero(t, info.SubscriptionId)
			assert.Zero(t, info.SubscriptionPostDelta)
		})
	}

	t.Run("TC3_RefundAndDuplicateRefund", func(t *testing.T) {
		ctx, info := newIssue38BillingFixture(t, issue38BillingCase{
			preference: "subscription_first", remaining: 99, wallet: 200, token: 300, allowOverflow: true,
		})
		session, apiErr := NewBillingSession(ctx, info, 100)
		require.Nil(t, apiErr)
		require.NotNil(t, session)
		require.Equal(t, BillingSourceWallet, info.BillingSource)
		assertIssue38Balances(t, 100, 200, 100, 901, true)
		session.Refund(ctx)
		session.Refund(ctx)
		// Wait for the observable token update, which follows the wallet refund.
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			var user model.User
			var token model.Token
			if !assert.NoError(c, model.DB.First(&user, issue38ID).Error) ||
				!assert.NoError(c, model.DB.First(&token, issue38ID).Error) {
				return
			}
			assert.Equal(c, 200, user.Quota)
			assert.Equal(c, 300, token.RemainQuota)
			assert.Zero(c, token.UsedQuota)
		}, 2*time.Second, time.Millisecond)
		session.Refund(ctx)
		assert.False(t, session.NeedsRefund())
		assertIssue38Balances(t, 200, 300, 0, 901, true)
		assertIssue38PreConsumeRecord(t, 0)
	})

	t.Run("TC6_NilRelayInfo", func(t *testing.T) {
		session, apiErr := NewBillingSession(nil, nil, 100)
		require.NotNil(t, apiErr)
		assert.Equal(t, types.ErrorCodeInvalidRequest, apiErr.GetErrorCode())
		assert.Nil(t, session)
	})
}
