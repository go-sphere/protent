package plugin

import "testing"

// The names are those ent gives its tables, so that a table of ent keeps its
// name when a message takes it over.
func TestTableName(t *testing.T) {
	for goName, want := range map[string]string{
		"Admin":         "admins",
		"AdminSession":  "admin_sessions",
		"KeyValueStore": "key_value_stores",
		"SMSOutbox":     "sms_outboxes",
		"APIKey":        "api_keys",
		"UserID":        "user_ids",
		"Category":      "categories",
		"Person":        "persons",
		"Equipment":     "equipment",
		"UserInfo":      "user_infos",
		"OAuth2Token":   "oauth2tokens",
	} {
		if got := tableName(goName); got != want {
			t.Errorf("tableName(%q) = %q, want %q", goName, got, want)
		}
	}
}
