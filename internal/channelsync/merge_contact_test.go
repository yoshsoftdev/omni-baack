package channelsync

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/omnichannel/omni-chan-v2/internal/contact"
	"github.com/omnichannel/omni-chan-v2/pkg/repository"
)

// phoneContacts is a one-contact store; only the methods mergeContact uses are implemented.
type phoneContacts struct {
	contact.Repository
	c *contact.Contact
}

func (p *phoneContacts) FindByPhone(_ context.Context, _ uuid.UUID, phone string) (*contact.Contact, error) {
	if p.c != nil && (p.c.Phone == phone || p.c.Phone == "+"+phone) {
		cp := *p.c
		return &cp, nil
	}
	return nil, repository.ErrNotFound
}
func (p *phoneContacts) Create(_ context.Context, c *contact.Contact) error { p.c = c; return nil }
func (p *phoneContacts) Update(_ context.Context, c *contact.Contact) error { p.c = c; return nil }

// Meta sends contact sync and history in either order; history (phone only) must not wipe names.
func TestMergeContactHistoryKeepsSyncedNames(t *testing.T) {
	ctx := context.Background()
	team := uuid.New()

	for _, firstName := range []string{"Sandi", ""} {
		repo := &phoneContacts{}
		// Contact sync first, then the history import for the same number.
		if _, err := mergeContact(ctx, repo, team, "6282288812003", "Sandi Pratama", firstName); err != nil {
			t.Fatal(err)
		}
		wantCustomer := repo.c.CustomerName
		if _, err := mergeContact(ctx, repo, team, "6282288812003", "6282288812003", ""); err != nil {
			t.Fatal(err)
		}
		if repo.c.ContactName != "Sandi Pratama" || repo.c.CustomerName != wantCustomer {
			t.Fatalf("first_name=%q: names overwritten: contact=%q customer=%q", firstName, repo.c.ContactName, repo.c.CustomerName)
		}
	}

	// History first creates a phone-only contact; contact sync later fills the names.
	repo := &phoneContacts{}
	if _, err := mergeContact(ctx, repo, team, "6282288812003", "6282288812003", ""); err != nil {
		t.Fatal(err)
	}
	if repo.c.ContactName != "6282288812003" {
		t.Fatalf("new history contact should fall back to phone, got %q", repo.c.ContactName)
	}
	if _, err := mergeContact(ctx, repo, team, "6282288812003", "Sandi Pratama", "Sandi"); err != nil {
		t.Fatal(err)
	}
	if repo.c.ContactName != "Sandi Pratama" || repo.c.CustomerName != "Sandi" {
		t.Fatalf("sync after history did not fill names: contact=%q customer=%q", repo.c.ContactName, repo.c.CustomerName)
	}
}
