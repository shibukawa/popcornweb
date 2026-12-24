// Package rooms is the application's tools/ tree for auction rooms: what the
// pages' forms post to, and what an MCP client calls as a Tool.
//
// Each of create.go, join.go, bid.go, message.go and close.go exports one
// function named after the file, which is the tool rooms.create, rooms.join,
// rooms.bid, rooms.message or rooms.close. This file exports no function, so
// it publishes nothing.
//
// Doc comments in this tree are what a model reads: a function's is the tool's
// description, and a type's and a field's are their schema descriptions.
//
// Who may do what to a room ("only the host closes it", "join before you
// bid") is decided here, inside each tool, because it depends on the room.
// A page's form, POST /_tool/ and tools/call all reach these functions, so a
// rule written anywhere else would be a rule one of them skips. Every tool
// that changes a room tells internal/lobby, which wakes the pages' live feeds.
package rooms

import (
	"context"
	"strconv"
	"strings"

	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/plugin/auth"
	"github.com/shibukawa/popcornweb/pw"
)

// Changed names the room a tool changed. Read rooms.get for the result.
type Changed struct {
	// RoomID identifies the room, for rooms.get.
	RoomID int `json:"roomId"`
}

// maxBidDollars keeps a figure clear of the overflow that turning dollars
// into cents would otherwise reach.
const maxBidDollars = 1_000_000_000

// openRoom reads the room a tool acts on, as the caller sees it, and refuses
// one that does not exist or no longer takes bids or comments.
func openRoom(ctx context.Context, roomID int) (auth.SessionData, queries.AuctionRoom, error) {
	user, err := viewer.Account(ctx)
	if err != nil {
		return auth.SessionData{}, queries.AuctionRoom{}, err
	}
	room, err := queries.GetAuctionRoom(ctx, roomID, user.AccountID)
	if err != nil {
		return auth.SessionData{}, queries.AuctionRoom{}, err
	}
	if room == nil {
		return auth.SessionData{}, queries.AuctionRoom{}, pw.ToolFailure("there is no auction room " + strconv.Itoa(roomID))
	}
	if room.Status != "open" {
		return auth.SessionData{}, queries.AuctionRoom{}, pw.ToolFailure("auction room " + strconv.Itoa(roomID) + " is closed")
	}
	return user, *room, nil
}

// parseAmountCents turns a dollar figure — "10" and "10.01" are both
// accepted — into the cents the database stores. The pattern check on the
// field has already settled the shape, so what is left to reject here is a
// figure too large to survive the multiplication.
func parseAmountCents(value string) (int, error) {
	whole, fraction, hasFraction := strings.Cut(value, ".")
	dollars, err := strconv.Atoi(whole)
	if err != nil || dollars > maxBidDollars {
		return 0, pw.ToolFailure("an amount must be at most " + strconv.Itoa(maxBidDollars) + " dollars")
	}
	if !hasFraction {
		return dollars * 100, nil
	}
	if len(fraction) == 1 {
		fraction += "0"
	}
	cents, err := strconv.Atoi(fraction)
	if err != nil {
		return 0, pw.ToolFailure("an amount is a dollar figure such as 10 or 10.01")
	}
	return dollars*100 + cents, nil
}

// formatCents spells cents as dollars for a tool's summary.
func formatCents(cents int) string {
	fraction := strconv.Itoa(cents % 100)
	if len(fraction) == 1 {
		fraction = "0" + fraction
	}
	return "$" + strconv.Itoa(cents/100) + "." + fraction
}

// isAuctionConflict reports the database triggers' refusals, which a
// concurrent change can still reach after the checks above passed.
func isAuctionConflict(err error) bool {
	message := err.Error()
	return strings.Contains(message, "auction room is not open") ||
		strings.Contains(message, "bid must be greater") ||
		strings.Contains(message, "only the room host") ||
		strings.Contains(message, "only a room participant")
}
