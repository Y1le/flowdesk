-- A project owns its own credits. There is no shared tenant purse.
CREATE TABLE credit_accounts (
    project_id text PRIMARY KEY REFERENCES projects(id),
    balance bigint NOT NULL DEFAULT 0 CHECK (balance >= 0),
    held bigint NOT NULL DEFAULT 0 CHECK (held >= 0),
    CHECK (balance + held <= 9007199254740991)
);

CREATE TABLE credit_orders (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    id text NOT NULL UNIQUE,
    project_id text NOT NULL REFERENCES credit_accounts(project_id),
    user_id text NOT NULL REFERENCES users(id),
    request_id text NOT NULL,
    provider text NOT NULL,
    product_id text NOT NULL,
    currency text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    amount_minor bigint NOT NULL CHECK (amount_minor BETWEEN 1 AND 9007199254740991),
    credits bigint NOT NULL CHECK (credits BETWEEN 1 AND 9007199254740991),
    state text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending','paid','refunded')),
    transaction_id text,
    refund_id text,
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((state='pending') = (transaction_id IS NULL)),
    CHECK ((state='refunded') = (refund_id IS NOT NULL)),
    UNIQUE (project_id,id),
    UNIQUE (project_id,request_id),
    UNIQUE (provider,transaction_id),
    UNIQUE (provider,refund_id)
);
CREATE INDEX credit_project_orders ON credit_orders(project_id,seq DESC);

CREATE TABLE credit_receipts (
    provider text NOT NULL,
    event_id text NOT NULL,
    project_id text NOT NULL,
    order_id text NOT NULL,
    transaction_id text NOT NULL,
    refund_id text NOT NULL,
    received_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider,event_id),
    FOREIGN KEY (project_id,order_id) REFERENCES credit_orders(project_id,id)
);

CREATE TABLE credit_holds (
    project_id text NOT NULL REFERENCES credit_accounts(project_id),
    ref text NOT NULL,
    user_id text NOT NULL REFERENCES users(id),
    feature text NOT NULL,
    rate_version text NOT NULL,
    reserved bigint NOT NULL CHECK (reserved > 0),
    charged bigint CHECK (charged BETWEEN 0 AND reserved),
    created_at timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    CHECK ((charged IS NULL) = (finished_at IS NULL)),
    PRIMARY KEY (project_id,ref)
);

-- Positive delta increases available funds; settle returns unused funds.
CREATE TABLE credit_ledger (
    seq bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id text NOT NULL REFERENCES credit_accounts(project_id),
    kind text NOT NULL CHECK (kind IN ('purchase','refund','hold','settle','release')),
    order_id text,
    hold_ref text,
    delta bigint NOT NULL,
    held_delta bigint NOT NULL,
    balance bigint NOT NULL CHECK (balance >= 0),
    held bigint NOT NULL CHECK (held >= 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((kind IN ('purchase','refund')) = (order_id IS NOT NULL)),
    CHECK ((order_id IS NULL) <> (hold_ref IS NULL)),
    CHECK (CASE kind
        WHEN 'purchase' THEN delta > 0 AND held_delta = 0
        WHEN 'refund' THEN delta < 0 AND held_delta = 0
        WHEN 'hold' THEN delta < 0 AND held_delta = -delta
        WHEN 'settle' THEN delta >= 0 AND held_delta < -delta
        WHEN 'release' THEN delta > 0 AND held_delta = -delta
    END),
    FOREIGN KEY (project_id,order_id) REFERENCES credit_orders(project_id,id),
    FOREIGN KEY (project_id,hold_ref) REFERENCES credit_holds(project_id,ref),
    UNIQUE (project_id,order_id,kind),
    UNIQUE (project_id,hold_ref,kind)
);
CREATE INDEX credit_project_entries ON credit_ledger(project_id,seq DESC);
CREATE UNIQUE INDEX credit_single_close ON credit_ledger(project_id,hold_ref) WHERE kind IN ('settle','release');
