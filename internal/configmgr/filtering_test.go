package configmgr_test

import (
	"testing"

	"github.com/AdguardTeam/AdGuardHome/internal/configmgr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewBlockingMode_noerror(t *testing.T) {
	t.Parallel()
	mode, err := configmgr.NewBlockingMode("noerror")
	require.NoError(t, err)
	assert.Equal(t, configmgr.BlockingModeNOERROR, mode)
}
