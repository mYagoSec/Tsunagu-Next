# Continuidade de desenvolvimento — Tsunagu-Next

Este repositório é o backend ativo do projeto Moku-Next.

- Repositório: https://github.com/mYagoSec/Tsunagu-Next
- Branch de trabalho: `work/windows-desktop`
- Base inicial: upstream Tsunagu 0.10.0, SHA `d96c6b3d7870b5c2ce3eb73903a866d5794f537c`
- Frontend associado: https://github.com/mYagoSec/Moku-Next
- Documentação central, roadmap, handoff, especificação, lista de funcionalidades e prompt de continuidade: https://github.com/mYagoSec/Moku-Next/tree/work/windows-desktop

## Regras de repositório

Trabalhar somente na branch `work/windows-desktop`. Não alterar `main`, upstream ou repositórios antigos. Os repositórios https://github.com/FujiKrieg/Moku e https://github.com/FujiKrieg/Tsunagu são referências de leitura para recuperar implementações e histórico, nunca destinos de commits, pushes ou workflows.

## Regra de preservação de metadados

Não desenvolver novas funcionalidades de conta, tracking, sincronização, score ou estatísticas externas para AniList/MyAnimeList. Porém, preservar sem alteração tudo o que já vier do upstream, inclusive enriquecimento de descrições, gêneros, tags, relações/obras alternativas e integrações/provedores como AniList/MangaBaka. Não remover, desativar, bloquear, substituir, refatorar ou quebrar chamadas, bibliotecas, dependências, dados ou contratos existentes. Tratar o comportamento herdado como congelado para não regressão.

## Execução

Consultar sempre a documentação central no Moku-Next antes de alterar o backend. Verificar o fluxo completo entre UI, adapter, API, backend, banco e testes. Toda mudança funcional relevante deve ser documentada com SHA, testes, riscos e compatibilidade. Proteger bancos/dados reais; usar fixtures e ambientes de teste isolados.
