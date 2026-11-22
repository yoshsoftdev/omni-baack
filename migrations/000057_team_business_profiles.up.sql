-- Business details collected once in Omni-Chan and pre-filled into Meta Embedded Signup.
CREATE TABLE IF NOT EXISTS team_business_profiles (
    team_id UUID PRIMARY KEY REFERENCES teams(id) ON DELETE CASCADE,
    data JSONB NOT NULL DEFAULT '{}'::jsonb,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
