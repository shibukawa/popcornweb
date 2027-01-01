package rooms

import (
	"context"
	"time"

	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// GetInput names one room.
type GetInput struct {
	// The room's id, as rooms.list reports it.
	ID int `input:"id" check:"required,min=1"`
}

// Room is one auction room, open or closed, with everything that happened in
// it.
type Room struct {
	// ID identifies the room.
	ID int `json:"id"`
	// Title is the room's name.
	Title string `json:"title"`
	// Subject is the item for sale.
	Subject string `json:"subject"`
	// SubjectDescription is the host's description of the item.
	SubjectDescription string `json:"subjectDescription"`
	// CreatorName is the host's display name.
	CreatorName string `json:"creatorName"`
	// Status is "open" while bids are taken and "closed" after the host closed
	// the auction.
	Status string `json:"status"`
	// StartingAmount is the opening price, in cents.
	StartingAmount int `json:"startingAmount"`
	// CurrentAmount is the highest bid so far, or the starting amount when
	// nobody has bid. The next bid has to exceed it.
	CurrentAmount int `json:"currentAmount"`
	// HasWinningBid is true once anyone has bid.
	HasWinningBid bool `json:"hasWinningBid"`
	// WinningBidderName is the display name of the highest bidder.
	WinningBidderName string `json:"winningBidderName"`
	// CreatedAt is when the room opened.
	CreatedAt time.Time `json:"createdAt"`
	// ParticipantCount is how many people joined to bid.
	ParticipantCount int `json:"participantCount"`
	// ViewerIsCreator is true when the caller hosts the room, and so may post
	// comments and close it.
	ViewerIsCreator bool `json:"viewerIsCreator"`
	// ViewerIsParticipant is true when the caller joined it, and so may bid.
	ViewerIsParticipant bool `json:"viewerIsParticipant"`
	// Events is every bid and host comment, oldest first.
	Events []Event `json:"events"`
	// EventCount is the number of events.
	EventCount int `json:"eventCount"`
}

// Event is one bid or one host comment.
type Event struct {
	// ID orders the events.
	ID int `json:"id"`
	// EventType is "bid" or "host_message".
	EventType string `json:"eventType"`
	// Amount is the bid in cents, or 0 for a comment.
	Amount int `json:"amount"`
	// AuthorName is the bidder's or the host's display name.
	AuthorName string `json:"authorName"`
	// Message is the host's comment, or empty for a bid.
	Message string `json:"message"`
	// CreatedAt is when it happened.
	CreatedAt time.Time `json:"createdAt"`
}

// GetURI is the Resource's address, not a page URL.
const GetURI = "rooms/{id}"

// GetOptions: anyone may read it, signed in or not, so a visitor and an agent
// see the rooms before they sign in. It is not Public all the same: what it
// answers marks the caller's own rooms, so no shared cache may keep it.
var GetOptions = pw.ResourceOptions{Title: "Auction room"}

// Get returns one auction room, open or closed: the item, the current bid,
// the winner once closed, whether the caller hosts or joined it, and every bid
// and host comment so far.
func Get(ctx context.Context, in GetInput) (Room, error) {
	accountID := viewer.AccountID(ctx)
	row, err := queries.GetAuctionRoom(ctx, in.ID, accountID)
	if err != nil {
		return Room{}, err
	}
	if row == nil {
		return Room{}, pw.ErrNotFound
	}
	room := Room{
		ID:                  row.Id,
		Title:               row.Title,
		Subject:             row.Subject,
		SubjectDescription:  row.SubjectDescription,
		CreatorName:         row.CreatorName,
		Status:              row.Status,
		StartingAmount:      row.StartingAmount,
		CurrentAmount:       row.CurrentAmount,
		HasWinningBid:       row.HasWinningBid,
		WinningBidderName:   row.WinningBidderName,
		CreatedAt:           row.CreatedAt,
		ParticipantCount:    row.ParticipantCount,
		ViewerIsCreator:     row.ViewerIsCreator,
		ViewerIsParticipant: row.ViewerIsParticipant,
		Events:              make([]Event, 0, 16),
	}
	for event, err := range queries.ListAuctionHistory(ctx, in.ID) {
		if err != nil {
			return Room{}, err
		}
		room.Events = append(room.Events, Event{
			ID:         event.Id,
			EventType:  event.EventType,
			Amount:     event.Amount,
			AuthorName: event.AuthorName,
			Message:    event.Message,
			CreatedAt:  event.CreatedAt,
		})
	}
	room.EventCount = len(room.Events)
	return room, nil
}
