package querylog

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClient_JSON(t *testing.T) {
	testCases := []struct {
		name       string
		want       string
		persistent bool
	}{{
		name:       "persistent",
		want:       `{"disallowed":false,"disallowed_rule":"","name":"client","persistent":true}`,
		persistent: true,
	}, {
		name:       "runtime",
		want:       `{"disallowed":false,"disallowed_rule":"","name":"client","persistent":false}`,
		persistent: false,
	}}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			client := &Client{
				Name:       "client",
				Persistent: tc.persistent,
			}

			data, err := json.Marshal(client)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(data))
		})
	}
}
