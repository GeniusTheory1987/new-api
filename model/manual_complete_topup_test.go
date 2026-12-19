package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertUserForManualCompleteTopUpTest(t *testing.T, id int, quota int) *User {
	t.Helper()
	user := &User{
		Id:       id,
		Username: "manual_topup_test_user",
		Status:   common.UserStatusEnabled,
		Quota:    quota,
	}
	require.NoError(t, DB.Create(user).Error)
	return user
}

func insertTopUpForManualCompleteTopUpTest(t *testing.T, tradeNo string, userID int, provider string, method string, amount int64, money float64, status string) *TopUp {
	t.Helper()
	topUp := &TopUp{
		UserId:          userID,
		Amount:          amount,
		Money:           money,
		TradeNo:         tradeNo,
		PaymentMethod:   method,
		PaymentProvider: provider,
		CreateTime:      common.GetTimestamp(),
		Status:          status,
	}
	require.NoError(t, topUp.Insert())
	return topUp
}

func getUserQuotaForManualCompleteTopUpTest(t *testing.T, userID int) int {
	t.Helper()
	var user User
	require.NoError(t, DB.Select("quota").Where("id = ?", userID).First(&user).Error)
	return user.Quota
}

func TestManualCompleteTopUpCreditsProviderSpecificQuota(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	testCases := []struct {
		name            string
		paymentProvider string
		paymentMethod   string
		amount          int64
		money           float64
		wantQuota       int
	}{
		{
			name:            "creem amount is already in quota units",
			paymentProvider: PaymentProviderCreem,
			paymentMethod:   PaymentMethodCreem,
			amount:          1234567,
			money:           25,
			wantQuota:       1234567,
		},
		{
			name:            "stripe converts money with quota per unit",
			paymentProvider: PaymentProviderStripe,
			paymentMethod:   PaymentMethodStripe,
			amount:          99,
			money:           10.5,
			wantQuota:       5250000,
		},
		{
			name:            "generic provider converts amount with quota per unit",
			paymentProvider: PaymentProviderEpay,
			paymentMethod:   "alipay",
			amount:          2,
			money:           10,
			wantQuota:       1000000,
		},
	}

	for i, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForManualCompleteTopUpTest(t, 601+i, 0)
			tradeNo := "manual-topup-provider-" + tc.paymentProvider
			order := insertTopUpForManualCompleteTopUpTest(
				t,
				tradeNo,
				user.Id,
				tc.paymentProvider,
				tc.paymentMethod,
				tc.amount,
				tc.money,
				common.TopUpStatusPending,
			)

			require.NoError(t, ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))

			assert.Equal(t, tc.wantQuota, getUserQuotaForManualCompleteTopUpTest(t, user.Id))
			reloaded := GetTopUpByTradeNo(tradeNo)
			require.NotNil(t, reloaded)
			assert.Equal(t, common.TopUpStatusSuccess, reloaded.Status)
			assert.NotZero(t, reloaded.CompleteTime)
		})
	}
}

func TestManualCompleteTopUpCreemIsIdempotent(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	t.Run("repeat completion does not credit twice", func(t *testing.T) {
		truncateTables(t)
		user := insertUserForManualCompleteTopUpTest(t, 701, 11)
		order := insertTopUpForManualCompleteTopUpTest(
			t,
			"manual-topup-creem-repeat",
			user.Id,
			PaymentProviderCreem,
			PaymentMethodCreem,
			250000,
			5,
			common.TopUpStatusPending,
		)

		require.NoError(t, ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))
		assert.Equal(t, 250011, getUserQuotaForManualCompleteTopUpTest(t, user.Id))

		require.NoError(t, ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))
		assert.Equal(t, 250011, getUserQuotaForManualCompleteTopUpTest(t, user.Id))
	})

	t.Run("already successful order is not credited again", func(t *testing.T) {
		truncateTables(t)
		user := insertUserForManualCompleteTopUpTest(t, 702, 11)
		order := insertTopUpForManualCompleteTopUpTest(
			t,
			"manual-topup-creem-already-success",
			user.Id,
			PaymentProviderCreem,
			PaymentMethodCreem,
			250000,
			5,
			common.TopUpStatusSuccess,
		)

		require.NoError(t, ManualCompleteTopUp(order.TradeNo, "127.0.0.1"))
		assert.Equal(t, 11, getUserQuotaForManualCompleteTopUpTest(t, user.Id))
		assert.Equal(t, common.TopUpStatusSuccess, GetTopUpByTradeNo(order.TradeNo).Status)
	})
}

func TestManualCompleteTopUpRejectsInvalidQuota(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	testCases := []struct {
		name            string
		paymentProvider string
		paymentMethod   string
		amount          int64
		money           float64
	}{
		{
			name:            "creem zero amount",
			paymentProvider: PaymentProviderCreem,
			paymentMethod:   PaymentMethodCreem,
			amount:          0,
			money:           5,
		},
		{
			name:            "creem negative amount",
			paymentProvider: PaymentProviderCreem,
			paymentMethod:   PaymentMethodCreem,
			amount:          -100,
			money:           5,
		},
		{
			name:            "stripe zero money",
			paymentProvider: PaymentProviderStripe,
			paymentMethod:   PaymentMethodStripe,
			amount:          10,
			money:           0,
		},
		{
			name:            "generic zero amount",
			paymentProvider: PaymentProviderEpay,
			paymentMethod:   "alipay",
			amount:          0,
			money:           5,
		},
	}

	for i, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForManualCompleteTopUpTest(t, 801+i, 42)
			tradeNo := "manual-topup-invalid-" + tc.paymentProvider + "-" + string(rune('a'+i))
			insertTopUpForManualCompleteTopUpTest(
				t,
				tradeNo,
				user.Id,
				tc.paymentProvider,
				tc.paymentMethod,
				tc.amount,
				tc.money,
				common.TopUpStatusPending,
			)

			err := ManualCompleteTopUp(tradeNo, "127.0.0.1")
			require.ErrorIs(t, err, ErrInvalidTopUpQuota)
			assert.Equal(t, 42, getUserQuotaForManualCompleteTopUpTest(t, user.Id))
			assert.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(tradeNo).Status)
		})
	}
}

func TestManualCompleteTopUpRejectsNonPendingOrder(t *testing.T) {
	oldQuotaPerUnit := common.QuotaPerUnit
	common.QuotaPerUnit = 500000
	t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })

	for i, status := range []string{common.TopUpStatusExpired, common.TopUpStatusFailed} {
		t.Run(status, func(t *testing.T) {
			truncateTables(t)
			user := insertUserForManualCompleteTopUpTest(t, 901+i, 42)
			tradeNo := "manual-topup-non-pending-" + status
			insertTopUpForManualCompleteTopUpTest(
				t,
				tradeNo,
				user.Id,
				PaymentProviderCreem,
				PaymentMethodCreem,
				250000,
				5,
				status,
			)

			err := ManualCompleteTopUp(tradeNo, "127.0.0.1")
			require.Error(t, err)
			assert.Equal(t, "Order is not pending payment and cannot be completed", err.Error())
			assert.Equal(t, 42, getUserQuotaForManualCompleteTopUpTest(t, user.Id))
			assert.Equal(t, status, GetTopUpByTradeNo(tradeNo).Status)
		})
	}
}
