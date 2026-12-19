package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseLoginPasswordConcurrencyLimit(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		want    int
		wantErr bool
	}{
		{name: "empty means unlimited", value: "", want: 0},
		{name: "zero means unlimited", value: "0", want: 0},
		{name: "positive limit", value: "2", want: 2},
		{name: "trims whitespace", value: " 4 ", want: 4},
		{name: "negative rejected", value: "-1", wantErr: true},
		{name: "non numeric rejected", value: "abc", wantErr: true},
		{name: "fraction rejected", value: "1.5", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseLoginPasswordConcurrencyLimit(tc.value)
			if tc.wantErr {
				require.Error(t, err)
				assert.Equal(t, 0, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLoginPasswordConcurrencyLimitFromEnv(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  int
	}{
		{name: "unset empty is unlimited", value: "", want: 0},
		{name: "zero is unlimited", value: "0", want: 0},
		{name: "configured positive", value: "2", want: 2},
		{name: "invalid falls back to unlimited", value: "-3", want: 0},
		{name: "garbage falls back to unlimited", value: "nope", want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(LoginPasswordConcurrencyLimitEnv, tc.value)
			assert.Equal(t, tc.want, loginPasswordConcurrencyLimitFromEnv())
		})
	}
}
