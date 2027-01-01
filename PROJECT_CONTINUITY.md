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

## Estado de implementação do Lote 1 — 01/01/2027

- HEAD da implementação funcional atual: 7e6315c5ca4ae0db4f0a7b415874364c66b213d6. O Lote 1 permanece aberto até CI/Setup e teste integrado do usuário.
- O importador .tachibk do baseline 0.10 descartava entradas quando a Source não estava instalada. A branch de trabalho agora preserva as obras como MediaSource não atribuída com legacy_source_id, em vez de ignorá-las.
- Source ID somente reassocia automaticamente quando é único. Source ID ambíguo, incluindo duplicidade de registros do mesmo par Source ID/External ID, não escolhe a primeira linha nem faz associação por título/nome.
- Extensões conhecidas, mas não instaladas, preservam sua identidade sem instalar/baixar binário. Reassociação funciona para extensões que retornam e para Source ID populado posteriormente; proveniência persiste através de remoções/reinstalações repetidas.
- Importação restaura DateAdded, descrição por MediaSource, status, autor/artista, gêneros, pastas, capítulos, data de upload/fetch, bookmark, read, LastPageRead (conversão 0-based para 1-based), histórico e metadados de tracking passivo quando já existe conta. Reimportação é idempotente.
- Importação não sobrescreve media.description enriquecida por provedores herdados, inclusive AniList/MangaBaka; descrição do backup fica na MediaSource. Nenhuma nova integração de tracking foi adicionada.
- Migrations adicionadas: 0045_mihon_unavailable_sources.sql e 0046_imported_chapter_fetch_date.sql. Testes novos em backend/internal/backup/importdb_test.go cobrem Sources ausentes, não instaladas, ambíguas, reassociação, remoção/reinstalação repetida, página, data de fetch, histórico e proteção de descrição.
- Validação Go/SQLC/Gradle ainda pendente: GitHub Actions não expôs run/check para o HEAD Tsunagu. O Setup Windows do Moku fará validação local do checkout exato se não houver run remoto; essa execução será registrada como local, não como CI remoto.
- Não aplicar migrations em banco real nem alterar AppData, instalação normal ou backups do usuário.

A documentação central e o registro cronológico permanecem em Moku-Next, branch work/windows-desktop.

## Correções pós-primeira validação Windows — 01/01/2027

A primeira validação integrada do backend foi feita por engano no runner Windows, usando `go test ./...`. O log identificou:
- um teste novo do importador tentando converter `added_at` via `strftime('%s', ...)`; a asserção agora lê o campo como `sql.NullTime` e compara `UnixMilli`, exercitando a data real sem depender do parser de texto do SQLite;
- dois testes preexistentes dependentes do sistema operacional: configuração que assume caminhos Unix e teste de encerramento de processo que usa sinal POSIX. São esperados no runner Linux do CI normal; não são apropriados como gate da etapa de empacotamento Windows;
- os comandos `go build ./...` e `go vet ./...` passaram antes do início dos testes.
  
Correções adicionais commitadas em `4dcacc6be569beccda455225e92c127353739d60`:
- a importação só habilita uma extensão desabilitada se ela estiver instalada; não muda `enabled` em uma extensão conhecida mas sem binário instalado;
- novo teste confirma que a importação conserva o estado de instalação/habilitação da extensão não instalada;
- triggers `mihon_source_relink_after_delete` e `mihon_source_relink_after_source_id_change` reassociam apenas MediaSources sem package provenance quando o Source ID anteriormente ambíguo passa a ser único;
- teste amplia o caso de Source ID duplicado: preserva sem associação enquanto ambíguo e associa à única extensão restante depois que o conflito desaparece.

O workflow Windows do Moku foi reestruturado para ter um job Ubuntu obrigatório que fixa o SHA de `work/windows-desktop`, executa `go build ./...`, `go vet ./...`, `go test ./...` e as seis cross-compilações. O job Windows depende desse output de SHA, faz checkout do mesmo commit e compila o executável Windows usado no Setup. Os testes Gradle continuam no job de construção Windows antes da embalagem. Não confundir essa validação local do workflow com um run remoto do Tsunagu Actions, que segue sem aparecer pela API.

O Setup falho da rodada anterior não foi entregue. Ainda não há artefato apto para teste manual.
