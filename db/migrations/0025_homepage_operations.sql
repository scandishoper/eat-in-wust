-- SQL-managed operational configuration, never a directly editable public collection.
CREATE TABLE homepage_layouts (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  scope_key text NOT NULL UNIQUE,
  revision integer NOT NULL DEFAULT 0 CHECK (revision >= 0),
  draft jsonb NOT NULL CHECK (jsonb_typeof(draft) = 'object'),
  published jsonb CHECK (jsonb_typeof(published) = 'object'),
  previous jsonb CHECK (jsonb_typeof(previous) = 'object'),
  published_at timestamptz,
  updated_at timestamptz NOT NULL DEFAULT now()
);
