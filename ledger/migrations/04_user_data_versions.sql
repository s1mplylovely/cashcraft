-- Версия данных пользователя для инвалидации кеша
-- +goose Up
-- +goose StatementBegin
CREATE TABLE user_data_versions (
    user_id TEXT   PRIMARY KEY,
    version BIGINT NOT NULL DEFAULT 0
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS user_data_versions;
-- +goose StatementEnd
