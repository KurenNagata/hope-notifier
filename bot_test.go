//go:build !nobot

package main

import (
	"encoding/json"
	"testing"
)

func TestMentionPolicy(t *testing.T) {
	t.Run("with_users", func(t *testing.T) {
		b, err := json.Marshal(mentionPolicy([]string{"123"}))
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		parse, ok := m["parse"].([]any)
		if !ok || len(parse) != 0 {
			t.Errorf("parse = %#v, want empty array", m["parse"])
		}
		users, ok := m["users"].([]any)
		if !ok || len(users) != 1 || users[0] != "123" {
			t.Errorf("users = %#v, want [\"123\"]", m["users"])
		}
		replied, ok := m["replied_user"].(bool)
		if !ok || replied {
			t.Errorf("replied_user = %#v, want false", m["replied_user"])
		}
	})

	t.Run("nil_users", func(t *testing.T) {
		b, err := json.Marshal(mentionPolicy(nil))
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		parse, ok := m["parse"].([]any)
		if !ok || len(parse) != 0 {
			t.Errorf("parse = %#v, want empty array", m["parse"])
		}
	})
}

func TestMentionPolicyDropsEmptyIDs(t *testing.T) {
	got := mentionPolicy([]string{"", "123", ""})
	if len(got.Users) != 1 || got.Users[0] != "123" {
		t.Errorf("Users = %#v, want [\"123\"]", got.Users)
	}
	if got.Users = nil; len(mentionPolicy([]string{""}).Users) != 0 {
		t.Errorf("空文字だけのとき Users が空になっていない")
	}
}
