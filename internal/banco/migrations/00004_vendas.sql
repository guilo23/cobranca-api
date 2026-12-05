-- +goose Up
CREATE TABLE clientes (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    cpf           text        NOT NULL UNIQUE CHECK (cpf ~ '^[0-9]{11}$'),
    nome          text        NOT NULL CHECK (nome <> ''),
    email         text        NOT NULL CHECK (email <> ''),
    telefone      text        NOT NULL CHECK (telefone <> ''),
    criado_em     timestamptz NOT NULL DEFAULT now(),
    atualizado_em timestamptz NOT NULL DEFAULT now()
);

-- nome, email e telefone são os da própria linha; os do cliente são os mais recentes.
CREATE TABLE vendas (
    id                      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    evento_id               bigint      NOT NULL REFERENCES eventos (id),
    linha_id                text        NOT NULL CHECK (linha_id <> ''),
    cliente_id              bigint      NOT NULL REFERENCES clientes (id),
    nome                    text        NOT NULL,
    email                   text        NOT NULL,
    telefone                text        NOT NULL,
    quantidade              integer     NOT NULL CHECK (quantidade >= 1),
    preco_unitario_centavos bigint      NOT NULL CHECK (preco_unitario_centavos > 0),
    valor_total_centavos    bigint      NOT NULL,
    metodo                  text        NOT NULL CHECK (metodo IN ('pix', 'cartao')),
    parcelas                integer     CHECK (parcelas BETWEEN 1 AND 12),
    dia_pagamento           integer     CHECK (dia_pagamento BETWEEN 1 AND 31),
    status                  text        NOT NULL DEFAULT 'pendente' CHECK (status IN (
        'pendente', 'aguardando_titulares', 'aguardando_pagamento', 'parcelando', 'paga',
        'rejeitada', 'expirada', 'inadimplente', 'cancelada')),
    -- Último conteúdo da linha já tratado, ou 'apagada'. Evita repetir efeito e alerta.
    linha_vista             text        NOT NULL,
    criado_em               timestamptz NOT NULL DEFAULT now(),
    atualizado_em           timestamptz NOT NULL DEFAULT now(),
    UNIQUE (evento_id, linha_id),
    CONSTRAINT total_confere CHECK (valor_total_centavos = preco_unitario_centavos * quantidade),
    CONSTRAINT parcelas_por_metodo CHECK (
        (metodo = 'cartao' AND parcelas IS NULL AND dia_pagamento IS NULL)
        OR (metodo = 'pix' AND parcelas IS NOT NULL AND (parcelas >= 2) = (dia_pagamento IS NOT NULL))
    )
);
CREATE INDEX vendas_cliente_idx ON vendas (cliente_id);

-- Só a última execução de cada evento.
CREATE TABLE sincronizacoes (
    evento_id    bigint PRIMARY KEY REFERENCES eventos (id),
    executada_em timestamptz NOT NULL,
    origem       text        NOT NULL CHECK (origem IN ('gatilho', 'agendada', 'manual')),
    falha        text        NOT NULL DEFAULT '',
    novas        integer     NOT NULL DEFAULT 0,
    atualizadas  integer     NOT NULL DEFAULT 0,
    canceladas   integer     NOT NULL DEFAULT 0
);

CREATE TABLE erros_de_linha (
    evento_id bigint  NOT NULL REFERENCES eventos (id),
    linha     integer NOT NULL,
    linha_id  text    NOT NULL,
    motivo    text    NOT NULL,
    PRIMARY KEY (evento_id, linha)
);

CREATE TABLE alertas (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    venda_id  bigint      NOT NULL REFERENCES vendas (id),
    mensagem  text        NOT NULL,
    criado_em timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE alertas, erros_de_linha, sincronizacoes, vendas, clientes;
