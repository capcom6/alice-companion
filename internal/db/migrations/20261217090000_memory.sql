-- +goose Up
-- +goose StatementBegin
CREATE TABLE memory_facts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id TEXT NOT NULL,
    fact TEXT NOT NULL
);
CREATE INDEX idx_memory_facts_user_id ON memory_facts (user_id);
CREATE TABLE memory_turns (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id TEXT NOT NULL,
    utterance TEXT NOT NULL,
    reply TEXT NOT NULL
);
CREATE INDEX idx_memory_turns_user_id ON memory_turns (user_id);
-- +goose StatementEnd
---
-- +goose Down
-- +goose StatementBegin
DROP INDEX idx_memory_turns_user_id;
DROP TABLE memory_turns;
DROP INDEX idx_memory_facts_user_id;
DROP TABLE memory_facts;
-- +goose StatementEnd