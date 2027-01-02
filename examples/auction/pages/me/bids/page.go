// Package bids is the signed-in person's bids at /me/bids. The page reads the
// Resources me.get and me.bids, the same functions an MCP client reads, and
// holds no data and no handler of its own.
package bids

import (
	"net/url"
	"strconv"
	"time"

	"github.com/shibukawa/popcornweb/pw"
)

// Access: a person's bids are theirs, so the page is drawn only for them. A
// signed-out visitor is answered 401 with a way to sign in, and an agent is
// told it needs account:read, the same grant me.bids asks for.
var Access = pw.PageAccess{
	SignIn:      pw.SignInRequired,
	Scope:       "account:read",
	Title:       "Sign in to see your bids",
	Description: "Your bids are shown only to you.",
}

// RoomPath is the page of the room a bid was placed in.
func RoomPath(roomID int) url.URL {
	return url.URL{Path: "/rooms/" + strconv.Itoa(roomID)}
}

// FormatDollars renders the whole dollars of an amount in cents, grouped by
// thousands.
func FormatDollars(cents int) string {
	digits := strconv.Itoa(cents / 100)
	for index := len(digits) - 3; index > 0; index -= 3 {
		digits = digits[:index] + "," + digits[index:]
	}
	return digits
}

// FormatCents renders the two cent digits of an amount in cents.
func FormatCents(cents int) string {
	remainder := cents % 100
	if remainder < 10 {
		return "0" + strconv.Itoa(remainder)
	}
	return strconv.Itoa(remainder)
}

// FormatCreatedAt renders when a bid was placed.
func FormatCreatedAt(createdAt time.Time) string {
	return createdAt.Local().Format("Jan 2, 15:04")
}
