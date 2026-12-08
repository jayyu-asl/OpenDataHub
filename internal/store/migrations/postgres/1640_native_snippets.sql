CREATE TABLE IF NOT EXISTS configuration_native_snippet (
    snippet_id       varchar(64)  NOT NULL,
    cluster_name     varchar(191) NOT NULL,
    definition_id    varchar(191) NOT NULL,
    definition_major integer      NOT NULL,
    role             varchar(64)  NOT NULL,
    instance         varchar(64)  NOT NULL,
    snippet_key      varchar(128) NOT NULL,
    layer            varchar(16)  NOT NULL,
    snippet_value    text         NOT NULL,
    value_digest     varchar(64)  NOT NULL,
    actor            varchar(255) NOT NULL,
    recorded_at      timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (snippet_id),
    CONSTRAINT configuration_native_snippet_once UNIQUE (cluster_name, definition_id, definition_major, role, instance, snippet_key),
    CONSTRAINT configuration_native_snippet_layer CHECK (layer = 'native')
);
