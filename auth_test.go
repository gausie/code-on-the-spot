package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStoreKeyRejectsOtherAccounts(t *testing.T) {
	cfg := Config{Project: "p1"}
	for _, tc := range []struct{ key, want string }{
		{
			`{"type":"service_account","project_id":"p1","client_email":"admin@p1.iam.gserviceaccount.com"}`,
			"the key belongs to admin@p1.iam.gserviceaccount.com in project p1; spot needs a key of spot-cli@p1.iam.gserviceaccount.com",
		},
		{
			`{"type":"service_account","project_id":"p2","client_email":"spot-cli@p2.iam.gserviceaccount.com"}`,
			"the key belongs to spot-cli@p2.iam.gserviceaccount.com in project p2; spot needs a key of spot-cli@p1.iam.gserviceaccount.com",
		},
	} {
		err := storeKey(t.Context(), cfg, t.TempDir(), strings.NewReader(tc.key))
		assert.Equal(t, tc.want, err.Error())
	}
}
