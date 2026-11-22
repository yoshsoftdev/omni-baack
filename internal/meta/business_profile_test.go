package meta_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/omnichannel/omni-chan-v2/internal/config"
	metasvc "github.com/omnichannel/omni-chan-v2/internal/meta"
	"github.com/omnichannel/omni-chan-v2/pkg/repository"
)

type memProfiles struct {
	m map[uuid.UUID]metasvc.BusinessProfile
}

func (r *memProfiles) Get(_ context.Context, id uuid.UUID) (*metasvc.BusinessProfile, error) {
	p, ok := r.m[id]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &p, nil
}
func (r *memProfiles) Upsert(_ context.Context, id uuid.UUID, p *metasvc.BusinessProfile) error {
	r.m[id] = *p
	return nil
}

func TestBusinessProfileNormalize(t *testing.T) {
	p := metasvc.BusinessProfile{
		Name: "  Toko Sandi ", Email: "owner@toko.id", Website: "instagram.com/tokosandi",
		Phone:   metasvc.BusinessProfilePhone{Code: "+62", Number: "0812-3456 789"},
		Address: metasvc.BusinessProfileAddress{Country: "id", City: " Jakarta "},
	}
	if err := p.Normalize(); err != nil {
		t.Fatal(err)
	}
	if p.Name != "Toko Sandi" || p.Website != "https://instagram.com/tokosandi" || p.Phone.Code != "62" ||
		p.Phone.Number != "8123456789" || p.Address.Country != "ID" || p.Address.City != "Jakarta" {
		t.Fatalf("not normalized: %+v", p)
	}
	it := metasvc.BusinessProfile{Phone: metasvc.BusinessProfilePhone{Code: "39", Number: "06 1234567"}}
	if err := it.Normalize(); err != nil || it.Phone.Number != "061234567" {
		t.Fatalf("italian number must keep its 0: %q %v", it.Phone.Number, err)
	}
	if err := (&metasvc.BusinessProfile{}).Normalize(); err != nil {
		t.Fatalf("empty profile must be valid (all optional): %v", err)
	}

	bad := map[string]metasvc.BusinessProfile{
		"email":   {Email: "not-an-email"},
		"website": {Website: "ftp://x.com"},
		"no host": {Website: "localhost"},
		"country": {Address: metasvc.BusinessProfileAddress{Country: "IDN"}},
		"phone":   {Phone: metasvc.BusinessProfilePhone{Number: "812"}},
		"name":    {Name: strings.Repeat("a", 76)},
	}
	for name, p := range bad {
		if err := p.Normalize(); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

func TestBusinessProfileSaveAndGet(t *testing.T) {
	svc := metasvc.NewEmbeddedSignupService(&mockMetaClient{}, &signupChannelRepo{}, newMemorySessionRepo(), nil, config.MetaConfig{}, nil, nil)
	svc.SetAuthorizer(allowAll{})
	svc.SetBusinessProfiles(&memProfiles{m: map[uuid.UUID]metasvc.BusinessProfile{}})
	team := uuid.New()

	empty, err := svc.GetBusinessProfile(context.Background(), team, "owner")
	if err != nil || empty.Name != "" {
		t.Fatalf("unsaved profile should be empty: %+v %v", empty, err)
	}
	if _, err := svc.SaveBusinessProfile(context.Background(), team, "owner", metasvc.BusinessProfile{Name: "Toko", Website: "toko.id"}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetBusinessProfile(context.Background(), team, "owner")
	if err != nil || got.Name != "Toko" || got.Website != "https://toko.id" {
		t.Fatalf("got %+v %v", got, err)
	}
	if _, err := svc.SaveBusinessProfile(context.Background(), team, "owner", metasvc.BusinessProfile{Email: "bad"}); err == nil {
		t.Fatal("invalid profile must not save")
	}
}
