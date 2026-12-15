// Package user exposes the current user's profile.
package user

import (
	"github.com/google/uuid"

	"github.com/Gahyunlee23/duolune-server/gen/db"
)

// User is the public representation.
type User struct {
	ID                uuid.UUID `json:"id"`
	DisplayName       string    `json:"display_name"`
	PreferredLanguage string    `json:"preferred_language"`
	PreferredTone     string    `json:"preferred_tone"`
}

func From(u db.User) User {
	return User{u.ID, u.DisplayName, u.PreferredLanguage, u.PreferredTone}
}
