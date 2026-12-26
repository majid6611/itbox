CREATE TABLE task_boards (
	id bigserial PRIMARY KEY,
	name text NOT NULL,
	version bigint NOT NULL DEFAULT 1,
	created_by text NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE task_members (
	board_id bigint NOT NULL REFERENCES task_boards ON DELETE CASCADE,
	username text NOT NULL,
	is_admin boolean NOT NULL DEFAULT false,
	PRIMARY KEY (board_id, username)
);
CREATE INDEX task_members_username ON task_members (username);
CREATE TABLE task_columns (
	id bigserial PRIMARY KEY,
	board_id bigint NOT NULL REFERENCES task_boards ON DELETE CASCADE,
	name text NOT NULL,
	position int NOT NULL
);
CREATE INDEX task_columns_board ON task_columns (board_id);
CREATE TABLE task_cards (
	id bigserial PRIMARY KEY,
	board_id bigint NOT NULL REFERENCES task_boards ON DELETE CASCADE,
	column_id bigint NOT NULL REFERENCES task_columns,
	title text NOT NULL,
	description text NOT NULL DEFAULT '',
	assignee text,
	due date,
	position int NOT NULL,
	rev int NOT NULL DEFAULT 1,
	archived_at timestamptz,
	source text NOT NULL DEFAULT 'manual',
	source_ref text,
	created_by text NOT NULL,
	created_at timestamptz NOT NULL DEFAULT now(),
	updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX task_cards_board ON task_cards (board_id);
CREATE INDEX task_cards_column ON task_cards (column_id);
