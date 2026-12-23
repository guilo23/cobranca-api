-- +goose Up
-- ADR 0018: o admin tira o limite de extras por comprador de um evento, na hora
-- ou alguns dias antes dele. Não volta.
ALTER TABLE eventos
    ADD COLUMN extras_liberados_em timestamptz,
    -- Dias antes do evento da liberação programada; a hora é calculada da data.
    ADD COLUMN liberar_extras_dias integer CHECK (liberar_extras_dias >= 1),
    ADD CONSTRAINT liberado_nao_programa CHECK (extras_liberados_em IS NULL OR liberar_extras_dias IS NULL),
    -- Liberado, o limite deixa de valer e não prende mais a capacidade.
    DROP CONSTRAINT limite_ate_capacidade,
    ADD CONSTRAINT limite_ate_capacidade CHECK (
        extras_liberados_em IS NOT NULL OR limite_por_comprador <= capacidade - ingressos_no_pacote);

-- O link da liberação vale até o fim das vendas do evento, mesmo que ele mude;
-- valido_ate guarda o fim da época.
ALTER TABLE links_de_compra ADD COLUMN ate_fim_das_vendas boolean NOT NULL DEFAULT false;

-- O e-mail da liberação sai depois de todos os outros (prioridade 5).
ALTER TABLE emails
    DROP CONSTRAINT emails_tipo_check,
    ADD CONSTRAINT emails_tipo_check CHECK (tipo IN ('formulario', 'pagamento', 'cancelamento', 'ingresso', 'extras')),
    DROP CONSTRAINT emails_prioridade_check,
    ADD CONSTRAINT emails_prioridade_check CHECK (prioridade BETWEEN 1 AND 5);

-- +goose Down
DELETE FROM emails WHERE tipo = 'extras';
ALTER TABLE emails
    DROP CONSTRAINT emails_prioridade_check,
    ADD CONSTRAINT emails_prioridade_check CHECK (prioridade BETWEEN 1 AND 4),
    DROP CONSTRAINT emails_tipo_check,
    ADD CONSTRAINT emails_tipo_check CHECK (tipo IN ('formulario', 'pagamento', 'cancelamento', 'ingresso'));
ALTER TABLE links_de_compra DROP COLUMN ate_fim_das_vendas;
UPDATE eventos SET limite_por_comprador = least(limite_por_comprador, capacidade - ingressos_no_pacote)
    WHERE capacidade IS NOT NULL AND ingressos_no_pacote IS NOT NULL;
ALTER TABLE eventos
    DROP CONSTRAINT limite_ate_capacidade,
    ADD CONSTRAINT limite_ate_capacidade CHECK (limite_por_comprador <= capacidade - ingressos_no_pacote),
    DROP CONSTRAINT liberado_nao_programa,
    DROP COLUMN liberar_extras_dias,
    DROP COLUMN extras_liberados_em;
