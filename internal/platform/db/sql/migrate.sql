-- Version: 1.01
-- Description: Create clients, keys, accounts and certificates
CREATE TABLE clients (
	id         UUID        NOT NULL,
	name       TEXT        NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (id)
);

CREATE TABLE api_keys (
	id         UUID        NOT NULL,
	client_id  UUID        NOT NULL REFERENCES clients (id),
	hash       BYTEA       NOT NULL,
	prefix     TEXT        NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	revoked_at TIMESTAMPTZ,

	PRIMARY KEY (id),
	CONSTRAINT api_keys_hash_key UNIQUE (hash),
	CONSTRAINT api_keys_prefix_key UNIQUE (prefix)
);

CREATE TABLE accounts (
	id             UUID        NOT NULL,
	name           TEXT        NOT NULL,
	cnpj           CHAR(14)    NOT NULL CHECK (cnpj ~ '^[0-9]{14}$'),
	uf             SMALLINT    NOT NULL,
	env            SMALLINT    NOT NULL CHECK (env IN (1, 2)),
	ult_nsu        BIGINT      NOT NULL DEFAULT 0 CHECK (ult_nsu >= 0),
	next_scan_at   TIMESTAMPTZ NOT NULL,
	last_scan_at   TIMESTAMPTZ,
	last_cstat     TEXT        NOT NULL DEFAULT '',
	last_message   TEXT        NOT NULL DEFAULT '',
	paused         BOOLEAN     NOT NULL DEFAULT false,
	auto_ciencia   BOOLEAN     NOT NULL DEFAULT true,
	ciencia_cutoff TIMESTAMPTZ NOT NULL,
	created_at     TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (id),
	CONSTRAINT accounts_cnpj_env_key UNIQUE (cnpj, env)
);

CREATE TABLE client_accounts (
	client_id  UUID NOT NULL REFERENCES clients (id),
	account_id UUID NOT NULL REFERENCES accounts (id),

	PRIMARY KEY (client_id, account_id)
);

CREATE TABLE certificates (
	account_id  UUID        NOT NULL REFERENCES accounts (id),
	holder      TEXT        NOT NULL,
	cnpj        CHAR(14)    NOT NULL,
	not_after   TIMESTAMPTZ NOT NULL,
	key_id      TEXT        NOT NULL,
	pfx         BYTEA       NOT NULL,
	password    BYTEA       NOT NULL,
	uploaded_at TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (account_id)
);

-- Version: 1.02
-- Description: Create documents, notes and events
CREATE SEQUENCE note_seq;

CREATE TABLE dfe_docs (
	id          UUID        NOT NULL,
	account_id  UUID        NOT NULL REFERENCES accounts (id),
	nsu         BIGINT      NOT NULL,
	schema      TEXT        NOT NULL,
	xml         BYTEA       NOT NULL,
	received_at TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (id),
	CONSTRAINT dfe_docs_nsu_key UNIQUE (account_id, nsu)
);

CREATE TABLE notes (
	id               UUID        NOT NULL,
	account_id       UUID        NOT NULL REFERENCES accounts (id),
	key              CHAR(44)    NOT NULL,
	emit_cnpj        TEXT        NOT NULL DEFAULT '',
	emit_name        TEXT        NOT NULL DEFAULT '',
	total_cents      BIGINT      NOT NULL DEFAULT 0,
	issued_at        TIMESTAMPTZ,
	status           TEXT        NOT NULL CHECK (status IN ('resumo', 'completa', 'cancelada', 'denegada')),
	summary_doc_id   UUID        REFERENCES dfe_docs (id),
	full_doc_id      UUID        REFERENCES dfe_docs (id),
	ciencia          TEXT        NOT NULL DEFAULT 'pendente' CHECK (ciencia IN ('pendente', 'feita', 'falhou', 'nao_aplica')),
	ciencia_attempts INT         NOT NULL DEFAULT 0,
	ciencia_next_at  TIMESTAMPTZ,
	seq              BIGINT      NOT NULL,

	PRIMARY KEY (id),
	CONSTRAINT notes_key_key UNIQUE (account_id, key)
);

CREATE INDEX notes_account_seq ON notes (account_id, seq);

CREATE TABLE note_events (
	id          UUID        NOT NULL,
	note_id     UUID        NOT NULL REFERENCES notes (id),
	type        TEXT        NOT NULL,
	seq         INT         NOT NULL,
	description TEXT        NOT NULL DEFAULT '',
	at          TIMESTAMPTZ NOT NULL,
	origin      TEXT        NOT NULL CHECK (origin IN ('sefaz', 'folio')),
	cstat       TEXT        NOT NULL DEFAULT '',
	doc_id      UUID        REFERENCES dfe_docs (id),
	xml         BYTEA,

	PRIMARY KEY (id),
	CONSTRAINT note_events_key UNIQUE (note_id, type, seq, origin)
);

-- Version: 1.03
-- Description: Create emitters and issued notes, and let an account opt out of the scan
ALTER TABLE accounts ADD COLUMN scan_enabled BOOLEAN NOT NULL DEFAULT true;

CREATE TABLE emitters (
	account_id     UUID        NOT NULL REFERENCES accounts (id),
	data           JSONB       NOT NULL,
	serie          INT         NOT NULL CHECK (serie BETWEEN 0 AND 999),
	next_number    BIGINT      NOT NULL CHECK (next_number BETWEEN 1 AND 999999999),
	blocked_reason TEXT        NOT NULL DEFAULT '',
	updated_at     TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (account_id)
);

CREATE SEQUENCE emit_seq;

CREATE TABLE emit_nfes (
	id           UUID        NOT NULL,
	account_id   UUID        NOT NULL REFERENCES accounts (id),
	idem_key     TEXT        NOT NULL,
	body_hash    BYTEA       NOT NULL,
	reference    TEXT        NOT NULL DEFAULT '',
	request      JSONB       NOT NULL,
	status       TEXT        NOT NULL CHECK (status IN ('na_fila', 'enviando', 'verificando', 'autorizada', 'rejeitada', 'denegada', 'cancelando', 'cancelada')),
	serie        INT,
	numero       BIGINT,
	cnf          INT,
	key          CHAR(44),
	issued_at    TIMESTAMPTZ,
	signed_xml   BYTEA,
	proc_xml     BYTEA,
	recibo       TEXT        NOT NULL DEFAULT '',
	protocol     TEXT        NOT NULL DEFAULT '',
	last_cstat   TEXT        NOT NULL DEFAULT '',
	last_message TEXT        NOT NULL DEFAULT '',
	total_cents  BIGINT      NOT NULL,
	attempts     INT         NOT NULL DEFAULT 0,
	next_try_at  TIMESTAMPTZ NOT NULL,
	stuck        BOOLEAN     NOT NULL DEFAULT false,
	seq          BIGINT      NOT NULL,
	created_at   TIMESTAMPTZ NOT NULL,
	updated_at   TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (id),
	CONSTRAINT emit_nfes_idem_key UNIQUE (account_id, idem_key),
	CONSTRAINT emit_nfes_key_key UNIQUE (key)
);

-- A rejected note keeps its number and key as history; only the notes that
-- used the number at SEFAZ hold it, so the next note may reuse it.
CREATE UNIQUE INDEX emit_nfes_number_used ON emit_nfes (account_id, serie, numero)
	WHERE status IN ('autorizada', 'denegada', 'cancelando', 'cancelada');

CREATE INDEX emit_nfes_account_seq ON emit_nfes (account_id, seq);

-- Version: 1.04
-- Description: Count the claims of an issued note, to fence late writes
-- attempts goes back to 0 when an operator retries the note or the account
-- is blocked; claim_seq only goes up.
ALTER TABLE emit_nfes ADD COLUMN claim_seq BIGINT NOT NULL DEFAULT 0;

-- Version: 1.05
-- Description: Create the events of an issued note (the cancellation)
-- An event in na_fila is the one the worker still has to send; a note has
-- at most one. claim_seq fences late writes, as in emit_nfes.
CREATE TABLE emit_events (
	id            UUID        NOT NULL,
	nfe_id        UUID        NOT NULL REFERENCES emit_nfes (id),
	type          TEXT        NOT NULL,
	justification TEXT        NOT NULL DEFAULT '',
	status        TEXT        NOT NULL CHECK (status IN ('na_fila', 'homologado', 'recusado')),
	cstat         TEXT        NOT NULL DEFAULT '',
	message       TEXT        NOT NULL DEFAULT '',
	protocol      TEXT        NOT NULL DEFAULT '',
	xml           BYTEA,
	attempts      INT         NOT NULL DEFAULT 0,
	claim_seq     BIGINT      NOT NULL DEFAULT 0,
	next_try_at   TIMESTAMPTZ NOT NULL,
	created_at    TIMESTAMPTZ NOT NULL,
	updated_at    TIMESTAMPTZ NOT NULL,

	PRIMARY KEY (id)
);

CREATE INDEX emit_events_nfe ON emit_events (nfe_id, created_at);

CREATE UNIQUE INDEX emit_events_pending ON emit_events (nfe_id) WHERE status = 'na_fila';

-- Version: 1.06
-- Description: Let an event of an issued note be stuck, as a note is
-- A stuck event used all its attempts and waits for an operator.
ALTER TABLE emit_events ADD COLUMN stuck BOOLEAN NOT NULL DEFAULT false;
