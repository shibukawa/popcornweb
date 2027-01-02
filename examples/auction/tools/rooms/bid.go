package rooms

import (
	"context"
	"strconv"

	"auction/internal/lobby"
	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// BidInput is the bid to place.
type BidInput struct {
	// The room's id, as rooms.list reports it.
	RoomID int `input:"room_id" check:"required,min=1"`
	// The bid in dollars, such as "12" or "12.50". It has to exceed the
	// room's current amount.
	Amount string `input:"amount" check:"required,pattern=^[0-9]+([.][0-9][0-9]?)?$"`
}

// BidOptions: a bid adds to the room's history and loses nothing, but it
// commits the caller, so it is not idempotent. It cannot be taken back
// either, so Bid asks the person to confirm each one, and its own scope keeps
// it out of the bundle the other room tools share.
var BidOptions = pw.ToolOptions{Title: "Bid in an auction room", Scope: "rooms:bid", Effect: pw.EffectAdditive, ClosedWorld: true, Authorize: viewer.SignedIn, Page: "/rooms/{roomId}"}

// Bid places a bid in an open room the caller joined. The bid has to exceed
// the room's current amount, which rooms.get reports.
func Bid(ctx context.Context, in BidInput) (pw.ToolResult[Changed], error) {
	amount, err := parseAmountCents(in.Amount)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	user, room, err := openRoom(ctx, in.RoomID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if !room.ViewerIsParticipant {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("join auction room " + strconv.Itoa(in.RoomID) + " with rooms.join before bidding")
	}
	if amount <= room.CurrentAmount {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("bid above the current amount of " + formatCents(room.CurrentAmount))
	}
	// A bid is money the person owes if they win, so only they may agree to
	// it, on the site's own page, and only once the bid is one the room takes.
	if err := pw.Confirm(ctx, pw.Confirmation{
		Summary:   "Bid " + formatCents(amount) + " on " + room.Subject,
		Detail:    "In auction room " + strconv.Itoa(in.RoomID) + ", " + room.Title + ". The current amount is " + formatCents(room.CurrentAmount) + ". A bid cannot be withdrawn.",
		InBrowser: true,
	}); err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if _, err := queries.PlaceBid(ctx, in.RoomID, user.AccountID, amount); err != nil {
		if isAuctionConflict(err) {
			return pw.ToolResult[Changed]{}, pw.ToolFailure("the bid was rejected; read rooms.get for the current amount")
		}
		return pw.ToolResult[Changed]{}, err
	}
	lobby.NotifyRoomChanged(in.RoomID)
	return pw.ToolResult[Changed]{
		Structured: Changed{RoomID: in.RoomID},
		Text:       "Bid " + formatCents(amount) + " in auction room " + strconv.Itoa(in.RoomID) + ".",
	}, nil
}
