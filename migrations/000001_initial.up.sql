CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE users (
    id         text PRIMARY KEY,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE meetings (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    text NOT NULL REFERENCES users(id),
    file_name  text NOT NULL,
    file_data  bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX meetings_user_created_idx ON meetings(user_id, created_at DESC, id DESC);

CREATE TABLE tasks (
    meeting_id bigint PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
    status     text NOT NULL CHECK (status IN (
        'created',
        'processing',
        'transcribed',
        'summarized',
        'completed',
        'failed'
    )),
    error      text NOT NULL DEFAULT '',
    version    bigint NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE transcripts (
    meeting_id bigint PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
    text       text NOT NULL
);

CREATE TABLE summaries (
    meeting_id bigint PRIMARY KEY REFERENCES meetings(id) ON DELETE CASCADE,
    text       text NOT NULL
);

CREATE INDEX tasks_status_idx ON tasks(status, meeting_id);
CREATE INDEX transcripts_text_trgm_idx ON transcripts USING gin (text gin_trgm_ops);
CREATE INDEX summaries_text_trgm_idx ON summaries USING gin (text gin_trgm_ops);
