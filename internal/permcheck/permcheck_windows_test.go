//go:build windows

package permcheck_test

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/AdguardTeam/AdGuardHome/internal/permcheck"
	"github.com/AdguardTeam/golibs/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

// testTimeout is the common timeout for tests.
const testTimeout = 1 * time.Second

func TestNullDACL(t *testing.T) {
	workDir := t.TempDir()
	confPath := filepath.Join(workDir, "AdGuardHome.yaml")

	err := windows.SetNamedSecurityInfo(
		workDir,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		nil,
		nil,
	)
	require.NoError(t, err)

	buf := &bytes.Buffer{}
	l := slog.New(slog.NewTextHandler(buf, nil))
	ctx := testutil.ContextWithTimeout(t, testTimeout)

	permcheck.Check(ctx, l, workDir, workDir, workDir, workDir, confPath)
	assert.Contains(t, buf.String(), "level=WARN msg=\"unexpected access control entry\"")
	assert.Contains(t, buf.String(), "sid=S-1-1-0")

	assert.True(t, permcheck.NeedsMigration(ctx, l, workDir, confPath))

	// Don't check the resulting permissions, since changing the owner requires
	// administrator rights.
	permcheck.Migrate(ctx, l, workDir, workDir, workDir, workDir, confPath)
	assert.Contains(t, buf.String(), "msg=\"removing access control entry\"")
}
