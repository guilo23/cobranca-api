-- +goose Up
CREATE TABLE usuarios (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email      text        NOT NULL UNIQUE CHECK (email <> '' AND email = lower(email)),
    nome       text        NOT NULL CHECK (nome <> ''),
    senha_hash text        NOT NULL,
    criado_em  timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE usuarios;
