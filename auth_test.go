package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"golang.org/x/oauth2/google"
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

func TestADCAccount(t *testing.T) {
	email, err := adcAccount(t.Context(), &google.Credentials{JSON: []byte(`{"type":"service_account","client_email":"spot-cli@p1.iam.gserviceaccount.com"}`)})
	assert.NoError(t, err)
	assert.Equal(t, "spot-cli@p1.iam.gserviceaccount.com", email)

	// A person's gcloud login names no service account.
	_, err = adcAccount(t.Context(), &google.Credentials{JSON: []byte(`{"type":"authorized_user","client_id":"x"}`)})
	assert.EqualError(t, err, "authorized_user credentials name no service account")
}
