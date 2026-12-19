package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateLoginPasswordConcurrencyLimitOption(t *testing.T) {
	for _, valid := range []string{"0", "1", "2", "64"} {
		require.NoError(t, validateOptionValue(common.LoginPasswordConcurrencyLimitOption, valid), valid)
	}
	for _, invalid := range []string{"-1", "-100", "abc", "1.5"} {
		require.Error(t, validateOptionValue(common.LoginPasswordConcurrencyLimitOption, invalid), invalid)
	}
}

func TestUpdateOptionMapLoginPasswordConcurrencyLimit(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	previousMap := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	previousLimit := common.LoginPasswordConcurrencyLimit
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousMap
		common.LoginPasswordConcurrencyLimit = previousLimit
		common.OptionMapRWMutex.Unlock()
	})

	require.NoError(t, updateOptionMap(common.LoginPasswordConcurrencyLimitOption, "3"))
	assert.Equal(t, 3, common.LoginPasswordConcurrencyLimit)
	common.OptionMapRWMutex.RLock()
	assert.Equal(t, "3", common.OptionMap[common.LoginPasswordConcurrencyLimitOption])
	common.OptionMapRWMutex.RUnlock()

	require.NoError(t, updateOptionMap(common.LoginPasswordConcurrencyLimitOption, "0"))
	assert.Equal(t, 0, common.LoginPasswordConcurrencyLimit)

	require.Error(t, updateOptionMap(common.LoginPasswordConcurrencyLimitOption, "-5"))
	assert.Equal(t, 0, common.LoginPasswordConcurrencyLimit)
}
