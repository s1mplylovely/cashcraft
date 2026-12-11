-- +goose Up
-- +goose StatementBegin
ALTER TABLE budgets ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE budgets DROP CONSTRAINT budgets_category_key;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE budgets ADD CONSTRAINT budgets_user_category_key UNIQUE (user_id, category);
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE expenses ADD COLUMN user_id TEXT NOT NULL DEFAULT '';
-- +goose StatementEnd
-- +goose StatementBegin
CREATE INDEX idx_expenses_user_category_date ON expenses (user_id, category, date);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS idx_expenses_user_category_date;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE expenses DROP COLUMN user_id;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE budgets DROP CONSTRAINT budgets_user_category_key;
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE budgets ADD CONSTRAINT budgets_category_key UNIQUE (category);
-- +goose StatementEnd
-- +goose StatementBegin
ALTER TABLE budgets DROP COLUMN user_id;
-- +goose StatementEnd
