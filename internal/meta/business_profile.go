package meta

import (
	"context"
	"encoding/json"
	"errors"
	"net/mail"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/omnichannel/omni-chan-v2/pkg/database"
	"github.com/omnichannel/omni-chan-v2/pkg/repository"
	"github.com/omnichannel/omni-chan-v2/pkg/serviceerrors"
)

// BusinessProfile is entered once in Omni-Chan and injected into Embedded Signup
// (FB.login extras.setup.business) so the customer does not type it twice.
// Field shapes follow Meta's pre-filled data contract; Meta only uses them when the
// customer creates a new business portfolio in the popup.
type BusinessProfile struct {
	Name    string                 `json:"name"`
	Email   string                 `json:"email"`
	Website string                 `json:"website"`
	Phone   BusinessProfilePhone   `json:"phone"`
	Address BusinessProfileAddress `json:"address"`
}

type BusinessProfilePhone struct {
	Code   string `json:"code"`   // country calling code, digits only, e.g. "62"
	Number string `json:"number"` // without the calling code
}

type BusinessProfileAddress struct {
	StreetAddress1 string `json:"streetAddress1"`
	StreetAddress2 string `json:"streetAddress2"`
	City           string `json:"city"`
	State          string `json:"state"`
	ZipPostal      string `json:"zipPostal"`
	Country        string `json:"country"` // ISO 3166-1 alpha-2
}

type BusinessProfileRepository interface {
	Get(ctx context.Context, teamID uuid.UUID) (*BusinessProfile, error)
	Upsert(ctx context.Context, teamID uuid.UUID, p *BusinessProfile) error
}

// Normalize trims every field, adds https:// to a bare website and validates what is set.
// Every field is optional: the customer can still fill gaps in the Meta window.
func (p *BusinessProfile) Normalize() error {
	p.Name = strings.TrimSpace(p.Name)
	p.Email = strings.TrimSpace(p.Email)
	p.Website = strings.TrimSpace(p.Website)
	p.Phone.Code = strings.TrimPrefix(strings.TrimSpace(p.Phone.Code), "+")
	p.Phone.Number = digitsOnly(p.Phone.Number)
	if p.Phone.Code != "39" { // Italy keeps its leading 0 after the country code; elsewhere it is a trunk prefix.
		p.Phone.Number = strings.TrimLeft(p.Phone.Number, "0")
	}
	a := &p.Address
	a.StreetAddress1 = strings.TrimSpace(a.StreetAddress1)
	a.StreetAddress2 = strings.TrimSpace(a.StreetAddress2)
	a.City = strings.TrimSpace(a.City)
	a.State = strings.TrimSpace(a.State)
	a.ZipPostal = strings.TrimSpace(a.ZipPostal)
	a.Country = strings.ToUpper(strings.TrimSpace(a.Country))

	if len([]rune(p.Name)) > 75 {
		return serviceerrors.NewValidation("name", "must be at most 75 characters (Meta limit)")
	}
	if p.Email != "" {
		if addr, err := mail.ParseAddress(p.Email); err != nil || addr.Address != p.Email {
			return serviceerrors.NewValidation("email", "must be a valid email address")
		}
	}
	if p.Website != "" {
		if !strings.Contains(p.Website, "://") {
			p.Website = "https://" + p.Website
		}
		u, err := url.Parse(p.Website)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.Contains(u.Host, ".") {
			return serviceerrors.NewValidation("website", "must be a website or profile page URL, e.g. https://instagram.com/yourshop")
		}
	}
	if p.Phone.Code != "" && (digitsOnly(p.Phone.Code) != p.Phone.Code || len(p.Phone.Code) > 4) {
		return serviceerrors.NewValidation("phone.code", "must be a country calling code, e.g. 62")
	}
	if (p.Phone.Code == "") != (p.Phone.Number == "") {
		return serviceerrors.NewValidation("phone", "needs both the country code and the number")
	}
	if a.Country != "" && (len(a.Country) != 2 || strings.ToUpper(a.Country) != a.Country || !isASCIILetters(a.Country)) {
		return serviceerrors.NewValidation("address.country", "must be a 2-letter ISO code, e.g. ID")
	}
	return nil
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isASCIILetters(s string) bool {
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

// SetBusinessProfiles enables the pre-signup business profile endpoints.
func (s *EmbeddedSignupService) SetBusinessProfiles(r BusinessProfileRepository) { s.profiles = r }

// GetBusinessProfile returns the saved profile, or an empty one when none is saved yet.
func (s *EmbeddedSignupService) GetBusinessProfile(ctx context.Context, teamID uuid.UUID, role string) (*BusinessProfile, error) {
	if err := authorize(s.authz, role, permChannelManage); err != nil {
		return nil, err
	}
	if s.profiles == nil {
		return &BusinessProfile{}, nil
	}
	p, err := s.profiles.Get(ctx, teamID)
	if errors.Is(err, repository.ErrNotFound) {
		return &BusinessProfile{}, nil
	}
	return p, err
}

func (s *EmbeddedSignupService) SaveBusinessProfile(ctx context.Context, teamID uuid.UUID, role string, p BusinessProfile) (*BusinessProfile, error) {
	if err := authorize(s.authz, role, permChannelManage); err != nil {
		return nil, err
	}
	if s.profiles == nil {
		return nil, serviceerrors.NewValidation("business_profile", "business profile storage is not configured")
	}
	if err := p.Normalize(); err != nil {
		return nil, err
	}
	if err := s.profiles.Upsert(ctx, teamID, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

type PostgresBusinessProfileRepository struct {
	db *database.DB
}

func NewBusinessProfileRepository(db *database.DB) *PostgresBusinessProfileRepository {
	return &PostgresBusinessProfileRepository{db: db}
}

func (r *PostgresBusinessProfileRepository) Get(ctx context.Context, teamID uuid.UUID) (*BusinessProfile, error) {
	var raw []byte
	err := r.db.Pool.QueryRow(ctx, `SELECT data FROM team_business_profiles WHERE team_id = $1`, teamID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, repository.ErrNotFound
	}
	if err != nil {
		return nil, repository.MapError(err)
	}
	var p BusinessProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

func (r *PostgresBusinessProfileRepository) Upsert(ctx context.Context, teamID uuid.UUID, p *BusinessProfile) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = r.db.Pool.Exec(ctx, `
		INSERT INTO team_business_profiles (team_id, data, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (team_id) DO UPDATE SET data = EXCLUDED.data, updated_at = NOW()
	`, teamID, raw)
	return repository.MapError(err)
}
