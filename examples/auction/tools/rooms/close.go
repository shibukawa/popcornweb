package rooms

import (
	"context"
	"strconv"

	"auction/internal/lobby"
	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// CloseInput names the room to close.
type CloseInput struct {
	// The room's id, as rooms.list reports it.
	RoomID int `input:"room_id" check:"required,min=1"`
}

// CloseOptions leaves Effect at its destructive default: closing ends the
// auction for good, so Close asks the host to confirm it.
var CloseOptions = pw.ToolOptions{Title: "Close an auction room", Scope: "rooms:host", ClosedWorld: true, Authorize: viewer.SignedIn, Page: "/rooms/{roomId}"}

// Close ends the auction in an open room: no further bids or comments are
// accepted, and the highest bid wins. Only the room's host may close it.
func Close(ctx context.Context, in CloseInput) (pw.ToolResult[Changed], error) {
	user, room, err := openRoom(ctx, in.RoomID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if !room.ViewerIsCreator {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("only the host of auction room " + strconv.Itoa(in.RoomID) + " can close it")
	}
	outcome := "There are no bids, so nobody wins."
	if room.HasWinningBid {
		outcome = room.WinningBidderName + " wins at " + formatCents(room.CurrentAmount) + "."
	}
	if err := pw.Confirm(ctx, pw.Confirmation{
		Summary: "Close auction room " + strconv.Itoa(in.RoomID) + ", " + room.Title,
		Detail:  outcome + " No further bids or comments are accepted.",
	}); err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	result, err := queries.CloseAuctionRoom(ctx, in.RoomID, user.AccountID)
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return pw.ToolResult[Changed]{}, err
	}
	if affected == 0 {
		return pw.ToolResult[Changed]{}, pw.ToolFailure("auction room " + strconv.Itoa(in.RoomID) + " is already closed")
	}
	lobby.NotifyRoomChanged(in.RoomID)
	lobby.NotifyRoomsChanged()
	summary := "Closed auction room " + strconv.Itoa(in.RoomID) + " with no bids."
	if room.HasWinningBid {
		summary = "Closed auction room " + strconv.Itoa(in.RoomID) + "; " + room.WinningBidderName + " won at " + formatCents(room.CurrentAmount) + "."
	}
	return pw.ToolResult[Changed]{Structured: Changed{RoomID: in.RoomID}, Text: summary}, nil
}
