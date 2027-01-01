// Package rooms is the application's resources/ tree for auction rooms: what
// the pages read through load and their live feeds, and what an MCP client
// reads as a Resource.
//
// A file here exports one function, named after the file: list.go is the
// Resource rooms.list and get.go is rooms.get.
package rooms

import (
	"context"
	"time"

	"auction/internal/viewer"
	"auction/queries"

	"github.com/shibukawa/popcornweb/pw"
)

// Doc comments in this tree are what a model reads: a function's is its
// description, and a type's and a field's are their schema descriptions.
// Amounts are integer cents throughout, as the database stores them.

// ListInput takes nothing: List returns every open room.
type ListInput struct{}

// RoomList is every open room, newest first.
type RoomList struct {
	// Rooms is every open room, newest first.
	Rooms []RoomSummary `json:"rooms"`
	// Count is the number of open rooms.
	Count int `json:"count"`
}

// RoomSummary is one open room as the lobby lists it.
type RoomSummary struct {
	// ID identifies the room to rooms.get and to every rooms tool.
	ID int `json:"id"`
	// Title is the room's name.
	Title string `json:"title"`
	// Subject is the item for sale.
	Subject string `json:"subject"`
	// SubjectDescription is the host's description of the item.
	SubjectDescription string `json:"subjectDescription"`
	// CreatorName is the host's display name.
	CreatorName string `json:"creatorName"`
	// StartingAmount is the opening price, in cents.
	StartingAmount int `json:"startingAmount"`
	// CreatedAt is when the room opened.
	CreatedAt time.Time `json:"createdAt"`
	// ParticipantCount is how many people joined to bid.
	ParticipantCount int `json:"participantCount"`
	// ViewerIsCreator is true when the caller hosts the room.
	ViewerIsCreator bool `json:"viewerIsCreator"`
	// ViewerIsParticipant is true when the caller joined it and may bid.
	ViewerIsParticipant bool `json:"viewerIsParticipant"`
}

// ListURI is the Resource's address, not a page URL.
const ListURI = "rooms"

// ListOptions: anyone may read it, signed in or not, so a visitor and an agent
// see the rooms before they sign in. It is not Public all the same: what it
// answers marks the caller's own rooms, so no shared cache may keep it.
var ListOptions = pw.ResourceOptions{Title: "Open auction rooms"}

// List returns every open auction room, newest first, marked with whether the
// caller hosts or joined each one.
func List(ctx context.Context, in ListInput) (RoomList, error) {
	_ = in
	accountID := viewer.AccountID(ctx)
	list := RoomList{Rooms: make([]RoomSummary, 0, 16)}
	for row, err := range queries.ListOpenRooms(ctx, accountID) {
		if err != nil {
			return RoomList{}, err
		}
		list.Rooms = append(list.Rooms, RoomSummary{
			ID:                  row.Id,
			Title:               row.Title,
			Subject:             row.Subject,
			SubjectDescription:  row.SubjectDescription,
			CreatorName:         row.CreatorDisplayName,
			StartingAmount:      row.StartingAmount,
			CreatedAt:           row.CreatedAt,
			ParticipantCount:    row.ParticipantCount,
			ViewerIsCreator:     row.IsCreator,
			ViewerIsParticipant: row.IsParticipant,
		})
	}
	list.Count = len(list.Rooms)
	return list, nil
}
