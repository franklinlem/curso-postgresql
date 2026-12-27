CREATE TABLE tarefas (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    titulo     text NOT NULL,
    concluida  boolean NOT NULL DEFAULT false,
    criado_em  timestamptz NOT NULL DEFAULT now()
);
