package graphapi

import (
	"context"
	"errors"

	"github.com/quest-private/meta-backend/internal/store"
)

// A call is the sound and picture of a party. Everybody in the chat may join.

// StartCall puts the user in the party of a chat and rings the others if
// nobody was in it.
func (s *Service) StartCall(ctx context.Context, u store.User, chat string) (party string, err error) {
	x := s.webExec(ctx, u)
	g, err := x.myChat(chat)
	if err != nil {
		return "", err
	}
	if x.closed(g) || x.err != nil {
		return "", errors.Join(ErrRefused, x.err)
	}
	p, err := s.Store.EnsureParty(ctx, g.ID, u.ID)
	if err != nil {
		return "", err
	}
	in, err := s.Store.PartyUsers(ctx, p.ID, "joined")
	if err != nil {
		return "", err
	}
	if err := s.joinCall(ctx, p.ID, u); err != nil {
		return "", err
	}
	if len(in) == 0 {
		us, err := s.Store.GroupUsers(ctx, g.ID, "admin", "member")
		if err != nil {
			return "", err
		}
		for _, t := range us {
			if t.ID != u.ID && !x.relation(t.ID).blocked() {
				if err := s.inviteToParty(ctx, p.ID, t, u.ID); err != nil {
					return "", err
				}
			}
		}
	}
	return p.ID, nil
}

func (s *Service) joinCall(ctx context.Context, party string, u store.User) error {
	err := s.Store.JoinParty(ctx, party, u.ID)
	if errors.Is(err, store.ErrConflict) {
		return UserError("The call is full.")
	}
	return err
}

// JoinCall puts the user in a party that they may join.
func (s *Service) JoinCall(ctx context.Context, u store.User, party string) error {
	x := s.webExec(ctx, u)
	p, err := s.Store.PartyByID(ctx, party)
	if err != nil {
		return err
	}
	g, err := s.Store.GroupByID(ctx, p.GroupID)
	if err != nil {
		return err
	}
	by, err := s.Store.PartyInviter(ctx, p.ID, u.ID)
	if err != nil {
		return err
	}
	role := x.groupRole(g)
	if role == "banned" || !isMember(role) && by == "" && p.JoinPolicy != "DIRECT_JOIN" || x.closed(g) || x.err != nil {
		return errors.Join(ErrRefused, x.err)
	}
	return s.joinCall(ctx, p.ID, u)
}

// LeaveCall takes the user out of the party, unless they are in another one by now.
func (s *Service) LeaveCall(ctx context.Context, user, party string) error {
	p, err := s.Store.CurrentParty(ctx, user)
	if errors.Is(err, store.ErrNotFound) || err == nil && p.ID != party {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Store.LeaveParty(ctx, user)
}
