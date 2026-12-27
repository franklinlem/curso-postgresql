ALTER TABLE tarefas
    ADD COLUMN prioridade integer NOT NULL DEFAULT 0
    CHECK (prioridade BETWEEN 0 AND 3);

CREATE INDEX tarefas_pendentes_idx
    ON tarefas (criado_em)
    WHERE NOT concluida;
