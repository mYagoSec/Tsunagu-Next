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


## Import/export .tachibk round-trip update — 01/01/2027

**Current Tsunagu-Next HEAD:** `ea229080587964e9a968d66510c597fc638ed37e`.

The importer and exporter now have source-aware preservation:
- Import preserves media with missing extension binaries in a MediaSource row carrying `legacy_source_id`, without installing/downloading an extension or changing an uninstalled extension's enabled state.
- Ambiguous numeric Source IDs remain unassigned. When a conflict later disappears, triggers reattach only the unique matching source without package provenance; repeated uninstall/reinstall preserves the historical Source ID.
- Imported source descriptions, status, author/artist and genres are stored in MediaSource and resolved through the existing provider-first metadata resolver. This preserves provider enrichment (e.g. AniList/MangaBaka descriptions, people, genres/tags) rather than overwriting shared metadata. The same rule now applies to local-source imports.
- Export selects the active MediaSource identity, not `media.extension_id`. For an unavailable extension with no current extension_id, it uses its retained `legacy_source_id`; it fails closed if neither a current nor legacy Source ID exists rather than exporting as Local/Source ID 0.
- Export serializes the active Source's ExternalID, title, cover, description, status, authors, artists and source-specific genres, preventing provider-enriched shared metadata from being flattened into the source-specific Mihon fields.
- Export now includes `DateFetch` from `chapters.date_fetched_at`. `LastPageRead` (Mihon 0-based) and `BackupHistory` timestamps/durations were already exported by the baseline; the documentation has been corrected accordingly.
- Fixture round-trip regression now checks source ID/name, source-specific fields, source genres, read/bookmark, LastPageRead, DateFetch and History while the extension is absent. A real Suwayomi backup comparison is still required before marking migration fully accepted.

**New query/SQLC files:** `backend/internal/db/queries/mihon_import.sql` and `backend/internal/db/sqlcgen/mihon_import.sql.go` expose batched MediaSource provenance/metadata, source-specific genres and chapter fetch dates for export.

Validation:
- Full Go build/vet/tests and six target cross-compilations must run in the mandatory Ubuntu/Nix prerequisite job of Moku's Setup workflow, pinned to this exact branch SHA.
- The Windows job uses the same SHA to build the native backend and sandbox; Gradle tests/build remain mandatory.
- No final Setup is eligible until the new workflow run on the latest Tsunagu SHA succeeds. The prior run began before the provider-preservation and export commits and is stale.
- No real database, Suwayomi backup, AppData or normal installation has been modified.


## Export regression work committed — 01/01/2027

Tsunagu-Next `work/windows-desktop` current HEAD: `4e7f7436ad3376e618152724eb640f8e8ad82a9c` (source-aware export code at parent `ea229080587964e9a968d66510c597fc638ed37e`).

The exporter previously derived Mihon Source ID solely from `media.extension_id`. For a preserved entry whose extension was absent, this was NULL and the entry could be exported with Source ID 0, falsely identifying it as local. It now queries the active `MediaSource`, prefers the current extension Source ID, and falls back to `legacy_source_id`; when an extension source has neither, it fails explicitly rather than fabricating a local identity.

The exporter also now:
- exports `DateFetch` from the stored chapter fetch timestamp;
- continues exporting `LastPageRead` (Moku 1-based to Mihon 0-based) and `BackupHistory` (timestamps and duration), which were already supported in the previous exporter;
- emits the active Source's title, ExternalID, cover URL, description, status, author, artist and source-specific genres, without flattening provider-enriched shared metadata from AniList/MangaBaka into the Mihon Source fields.

SQL/SQLC additions:
- `ListMediaSourcesForBackup`: batched active Source provenance and source-specific fields, including legacy Source ID.
- `ListSourceGenresByIDs`: batched source-specific genres.
- `ListChapterFetchDatesByIDs`: chapter fetch timestamps.

The regression test `TestImportPreservesUnavailableMihonEntryAndReattachesWhenSourceReturns` performs export while the extension remains absent and checks Source ID/name, source-specific metadata/genders, read/bookmark, page, fetch date and history. Provider-preservation tests separately verify that imported source metadata does not overwrite provider description/author/artist/tags/genres.

The latest Moku Setup run `53150971603` resolves Tsunagu branch HEAD and validates it with Nix Go build/vet/test + six cross-compiles on Ubuntu before Windows backend and Gradle packaging. It had passed source checkout and Nix/cache setup and was inside the Go test step at last status check. Do not report validation success until that job and downstream Windows/Gradle/Setup gates complete.

A real .tachibk export/import comparison using a disposable Suwayomi backup remains required. Do not alter the user's original Suwayomi installation or backup.


### Atualização após go vet — 01/01/2027

- O job Linux/Nix da execução Moku Setup `53151850065` compilou o backend Go com sucesso, mas `go vet ./...` detectou um único erro no novo teste local: `backupDescription` estava declarado como constante e depois era usado por endereço no campo `Description: &backupDescription`.
- Corrigido em Tsunagu-Next commit `0efb392aed4aee53a69014d6be85f557c45197e6`: `backupDescription` agora é variável local endereçável. A alteração é apenas no fixture/teste; o comportamento de produção não foi alterado.
- `go test ./...` e as seis cross-compilações não foram executados na tentativa 53151850065 porque o gate vet falhou. O Setup foi bloqueado corretamente e não produziu artefato.
- Próxima rodada do Moku deve resolver e validar o branch após este commit; não considerar o SHA anterior verde.


### Segunda correção do Go vet no fixture DateAdded — 01/01/2027

- A segunda validação após o primeiro ajuste concluiu `go build ./...` com sucesso e voltou a falhar em `go vet ./...`.
- O erro agora era somente o formato da mensagem: `addedAt` foi corretamente migrado para `sql.NullTime`, mas o `t.Fatalf` ainda usava `%d`. Corrigido para `%+v` no commit `5200c8860fd2dc72cd58a5570021ebfc35ed1bb1`.
- A nova tentativa deverá fixar um SHA posterior a `5200c886`. Build/vet/tests/cross-compiles ainda não foram todos aprovados; não declarar backend verde com base nos dois builds parciais anteriores.


### Terceiro ajuste do fixture do provider tag — 01/01/2027

- No run Moku Setup `53152878922`, Go build e go vet passaram e a suíte completa `go test ./...` executou todos os pacotes, com duas falhas apenas nas novas asserções dos testes `TestImportLocalEntryPreservesProviderEnrichment` e `TestImportPreservesUnavailableMihonEntryAndReattachesWhenSourceReturns`.
- O fixture insere a tag fonte `Food`; o vocabulário `tagvocab` a normaliza corretamente para a forma canônica `Cooking` (Theme). O resolvedor preservou a tag; as consultas de teste estavam procurando o alias original.
- Corrigido em commit `4f93a99f7e51e4d6aee64c37bf2f04bdbd06e25e`: as duas asserções consultam `Cooking`, mantendo `Food` como valor recebido do provedor. A correção é apenas no fixture e também valida o mapeamento de alias.
- O workflow anterior não chegou às seis cross-compilações porque os testes falharam; frontend e Rust Moku passaram. Nova execução deve fixar o branch após este commit antes de considerar o backend verde.


### Reinstalação repetida com package name alterado — 01/01/2027

O run Moku Setup `53153778883` confirmou Go build e vet, mas a suíte completa falhou em `TestImportPreservesUnavailableMihonEntryAndReattachesWhenSourceReturns`: depois de remover e reinstalar a extensão uma segunda vez com package name diferente, a MediaSource não era reassociada.

Causa: os triggers de fallback por Source ID exigiam `package_name = ''`. Após uma primeira reassociação bem-sucedida, o trigger gravava o novo package_name na MediaSource. Quando a extensão era removida novamente, o package_name antigo ficava preservado; na segunda volta, o fallback numérico não a reconhecia.

Correção:
- Migration nova `0047_relink_legacy_sources_after_package_change.sql` remove/recria os quatro triggers de fallback para não exigirem package_name vazio.
- O relink por package name continua sendo a escolha mais forte: `title_sources_relink` associa primeiro as linhas cujo package_name bate exatamente.
- Só quando package-based relink não associa, o fallback por `legacy_source_id` atua, e somente se o Source ID numérico for único entre todas as extensões.
- A guarda de colisão de `(package_name, external_id)` continua impedindo criar vínculo duplicado.
- Migration 0045 permanece imutável; o ajuste está isolado na 0047.

O teste existente já cobre dois ciclos de remoção/reinstalação, incluindo package name diferente na segunda volta. A próxima execução deve provar esta migration no banco SQLite temporário e completar a suíte Go. O Setup anterior falhou antes das cross-compilações/Windows/Gradle e nenhum artefato foi entregue.


### Sandbox test portability for Windows runner — 01/01/2027

The Windows Setup workflow reached `gradle test`; 74 sandbox tests passed and two platform-sensitive assertions failed:
- `UriTest > builds on an existing url` expected the Unix-only literal `file:///tmp/a%20b`, although `Uri.fromFile(File(...))` correctly uses the host's absolute path.
- `TextLayoutTest > long text wraps and draws within the layout's height` used an exact floating-point comparison between Java AWT font advances and a 900px layout width; Windows font rasterizers can differ by fractional-pixel rounding.

Fixes in the current branch:
- `UriTest` now checks the URI scheme and verifies that the decoded path equals `File.absolutePath` on the executing OS, preserving the actual `Uri.fromFile` contract instead of hardcoding a POSIX path.
- `TextLayoutTest` calculates the widest line and allows only a 1px floating-point rendering tolerance. It still asserts that wrapping remains within the requested layout width, with a diagnostic maximum-width message.
- No tests were skipped or disabled. Runtime URI behavior and layout algorithm were not changed; only platform assumptions in tests were corrected.
- The failed installer run `53154663060` had backend Go build/vet/tests and six cross-compiles green, Windows backend compile green, but Gradle failed these two tests; no Tauri/NSIS artifact was made.
- The next Moku Setup run must include these test fixes and repeat the full chain: Linux/Nix Go, six cross-compiles, Windows backend, Gradle test/shadowJar, jlink runtime, component validation, Tauri/NSIS, manifest and SHA-256 verification.


## Atualização de continuidade — 01/01/2027 (DOC-020)

Tsunagu-Next `work/windows-desktop` HEAD: `bf59c4111009bf2bf71ded22ef2ba5966e1202da`.

- O endpoint `POST /api/backups/preview` decodifica .tachibk sem persistir upload e reconcilia por Source ID/ExternalID exatos, incluindo Source indisponível/ambígua, existente/nova, conflito, inválida/não associável e categorias. A operação é read-only.
- Moku-Next `ba06dedcbf1c0171e1354892c96389414134120c` chama a prévia primeiro e mantém bytes/nome até confirmação explícita; cancelar descarta o estado sem importar.
- O importador usa transações por obra, isola erros, mantém metadados de Source separados dos campos enriquecidos pelo resolvedor e pula entradas duplicadas/sem URL com warnings. Um par de proveniência persistida ambígua é recusado para aquela obra, sem associação automática.
- Foram adicionados limites de upload/arquivo/descompressão, cleanup de multipart e criação exclusiva para evitar sobrescrever backups existentes.
- Setup run anterior `53208087125` validou Go build/vet, mas falhou dois testes em Tsunagu `7a44eeb` (não é o HEAD atual); as expectativas foram corrigidas em `bf59c41`. Nova CI integrada ainda necessária. Nenhum Setup/artefato foi produzido.
- Não aplicar migrations em DB real nem importar/exportar backup real ainda; usar fixtures e cópias descartáveis. A documentação central e o log cronológico permanecem em Moku-Next.

## Atualização de continuidade — 01/01/2027 (DOC-021)

- O Integrated Setup run Moku `53209085452` resolveu e fixou Tsunagu `c0dc3792f4a1a64fd1c42accafa8e8cbb4d62d29` (confirmado no log: `HEAD is now at c0dc379`). O build Go revelou `undefined: err` nas linhas 155–157 de `backend/internal/api/rest/backup.go`, no ramo que lê backup armazenado.
- Correção committed em `c5ee3b9ee28f69d3743fa6e417f5028bc3f4afcc`: declarar o erro no escopo do handler, compartilhado pelos ramos arquivo armazenado/upload. Ainda não validado pela CI.
- Moku Desktop Validation `53209085365` e Windows Rust Validation `53209085337` passaram no Moku `c6583a43b674caff7d6e3d61b791af1d0e24cf9f`.
- O próximo run integrado precisa resolver o HEAD Tsunagu após este registro e passar por build/vet/test/cross-compile antes de executar as etapas Windows. Sem Setup/artefato até a conclusão.
- Não foi aberta nem alterada instalação, AppData, DB real ou backup real.


## Atualização de continuidade — DOC-2027-01-02-022 (02/01/2027)

**CI exata aprovada**
- Tsunagu SHA `f332219eaee5ce0632db0f123bd339a5884b52b1` foi fixado no job Linux/Nix e novamente checado no job Windows do Moku Integrated Setup run `53209540262`.
- Go build/vet/test e seis cross-compilações (Windows, Darwin, Linux; amd64 e arm64) passaram.
- No Windows, backend Go, Gradle `test`, `shadowJar`, jlink/runtime, Tauri e NSIS x64 passaram. Não houve mudança no código de AniList/MAL/MangaBaka; os testes de metadados/provedores continuam na suíte integral.
- Moku Desktop run `53209540332` e Rust Windows run `53209540276` também passaram no Moku `4e95e591a107602e042feaace5aa8b1287bcf5df`.

**Setup Lote 1**
- Artifact ID `18430680923`, SHA ZIP `def79ab62df9f4377367ea4550af621650d1274b7a870dce899c215bcd44fde5`.
- Executável `Moku-Next-Test_0.17.0_x64-setup.exe`; Tauri identifier `io.github.MokuProject.Moku.Next.Test`; installMode currentUser; NSIS hooks vazios.
- Executável extraído e hash recalculado: `3e2c344e49de80f240b03f19efd8e596fc0467ded9e627a84e4bae9ee0aa5bff`, igual ao sidecar e manifesto.
- Setup permanece isolado, não foi executado em instalação do usuário e não toca Moku/Moku Test normal, AppData existente ou firewall. O usuário precisa instalar/testar o app separado.

**Estado:** Lote 1 — AGUARDANDO TESTE DO USUÁRIO. Não avançar ao Lote 2 antes do review/aceite. Round-trip Suwayomi apenas com cópia descartável e perfil Moku Next Test; backup original intocado.


## Decisão compartilhada — variantes de scan de capítulo (02/01/2027)

O expansor de variantes de capítulo no Moku opera exclusivamente sobre os scans/edições oferecidos pela mesma extensão e Source selecionadas. O backend não deve agregar capítulos ou variantes de outras extensões, repositórios ou Sources associadas à mesma obra. A associação de várias Sources a uma obra é separada e não funde inventários de capítulos. A UI deve mostrar idioma e scanlator/edição quando disponíveis, sem repetir nome de Source/extensão/repositório por variante, e agrupar as alternativas por idioma. A decisão completa está em [Moku-Next ADR-0002](https://github.com/mYagoSec/Moku-Next/blob/work/windows-desktop/docs/adr/0002-chapter-scan-variant-scope.md).


## Continuidade compartilhada — 02/01/2027 (DOC-024)

A documentação central do produto permanece em `mYagoSec/Moku-Next` (`DOCUMENTATION_INDEX.md`, handoff, roadmap, plano, especificação e execução). Esta nota apenas aponta para o estado e fixa a responsabilidade do backend.

- Lote ativo em Moku: **Lote 1.5 — correções e revalidação do Lote 1**. O Lote 1 não foi aceito; Lote 2 está bloqueado.
- Causa do perfil compartilhado: o launcher do Moku resolvia o diretório de Tsunagu como `%APPDATA%\\Tsunagu`, ignorando o bundle ID do Moku Next Test. O Moku corrigiu isso no commit `af193b49a4bfad332a26427f6d50cb4a1f758624`, usando app-specific data dir estável. Moku Desktop CI `53280665944` e Windows Rust CI `53280665943` passaram; runtime Windows ainda precisa confirmar o caminho efetivo.
- Não apagar, limpar, mover ou migrar automaticamente `%APPDATA%\\Tsunagu`. A nova instalação Moku Next Test deve ter perfil app-specific próprio e estável.
- O Setup `L1-v1.0.0` foi retirado. O candidato `L1-v1.0.1`/app `0.17.1` está PLANNED; não liberar Setup até os gates do Lote 1.5.
- A importação do backup pessoal Suwayomi foi adiada para o início do Lote 2, depois do aceite do Lote 1; testar o backend/importador com fixtures e DBs descartáveis até lá.
- Separar os códigos publicados das variantes de extensão ALL/EN/PT-BR das opções nativas de idioma de conteúdo dentro da extensão ALL e do idioma individual de cada scan. Não tratar ALL como agregador/fallback nem inferir idioma de scan.
- A política de releases por lote e o estado detalhado estão em Moku `docs/BUILD_VERSIONING_POLICY.md`, `BUILD-RELEASE.json` e `CURRENT_HANDOFF.md`.


## Auditoria de variantes de idioma — DOC-2027-01-02-025 (02/01/2027)

A documentação canônica e detalhada permanece em `mYagoSec/Moku-Next`:
- `docs/USER_APPROVED_FUNCTIONAL_SPECIFICATION.md` §§2.3–2.5;
- `docs/MOKU_TSUNAGU_BATCH_ROADMAP.md`;
- `CURRENT_HANDOFF.md`;
- `docs/PROJECT_EXECUTION_PLAN.md`;
- `docs/MASTER_CONTINUITY_PROMPT_MOKU_TSUNAGU.md`;
- `docs/EXECUTION_LOG.md`.

A auditoria do Tsunagu confirmou quatro camadas separadas:
1. Idioma/código da extensão base no catálogo (`extensions.lang`); as queries de catálogo excluem packages `#`.
2. Sources adicionais por idioma reportadas pela extensão, identificadas como `package#sourceId`; começam `enabled=false`, e só entram na lista navegável quando habilitadas individualmente.
3. Preferências nativas da Source que controlam o idioma do conteúdo retornado (por exemplo, uma Source ALL que pode expor PT-BR/EN).
4. Idioma individual por scan/capítulo, apenas quando o metadado da própria extensão/backend existir.

O comportamento está coberto por `backend/internal/sync/extension_languages_test.go::TestEveryLanguageOfAnExtensionBecomesASourceOfItsOwn`. O painel Moku de configurações da extensão expõe o switch de navegação das Sources adicionais; isso não se confunde com o filtro de catálogo, que começa como `null = All`.

O relato de que extensões não aparecem quando nenhuma língua está selecionada ainda precisa ser associado à tela/controle exato. Não mudar o backend ou o comportamento nativo até reproduzir a rota e confirmar qual das camadas está sendo usada. Não inferir idioma de scan, não tratar ALL como agregador/fallback universal e não misturar Sources na leitura.

## Continuidade Moku/Tsunagu — validação DOC-027/028 (02/01/2027)

- A correção mais recente no lado Moku faz o filtro explícito ALL/EN/PT-BR selecionar também o package/Source primário do card; antes, o grupo podia aparecer no filtro PT-BR e ainda operar sobre o package ALL/EN por causa de `preferredExtensionLang`. Código Moku `a1acfe06fdedbddf6e16eeab324603204ea139ca`; Desktop e Windows Rust CI concluíram success (`53283148561`, `53283148585`).
- Não houve alteração do backend Tsunagu para essa correção. As quatro camadas de idioma continuam separadas: lang de catálogo, Sources adicionais `package#sourceId` com toggle, configurações de conteúdo da Source e idioma individual do scan.
- Setup automático antigo `53280665954` gerou artifact `18458753842`, mas foi acionado por push, não tem release ID e usa app version `0.17.0`; está classificado como não distribuível. Candidato oficial segue `L1-v1.0.1`/`0.17.1`, PLANNED, no handoff canônico do Moku.
- Estado geral segue Lote 1.5; não importar backup pessoal Suwayomi até começo do Lote 2 depois do aceite do Lote 1.

## DOC-2027-01-02-032 — Reader sempre consulta a Source do capítulo (02/01/2027)

O backend atual usava `titles.Try` para resolver páginas e imagens manga; esse helper consultava primeiro uma Source alternativa lembrada por 30 minutos e podia então retornar conteúdo de outro `source_id`. O SQL `ListChapterAlternates` também não filtrava idioma. O fork antigo restringia a alternativa a idiomas conhecidos/iguais, mas o requisito vigente não permite misturar Sources na leitura.

Tsunagu implementa `Serving.Own(ctx, chapterID)`, que retorna o contexto ligado ao `source_id` do próprio capítulo e ignora fallback lembrado. Graph `Chapter.Pages`, REST `servePage`, `warmChapter` e `serveText` passam a usar somente essa Source; páginas/texto locais continuam sendo servidos antes do acesso à extensão. O mecanismo genérico `titles.Try` fica intacto para rotas fora do caminho manga/novel. Teste novo `TestOwnKeepsChapterSourceAfterFallbackWasRemembered` valida a diferença entre fallback genérico e leitura exata.

Código: `0cef187bdeafa13b0087feb9a608a623ca1d0488`; import cleanup: `d08404026996b201d060ec2be80b83fb0ffcf7b0`; HEAD anterior ao registro: `becef41af4e0b43fb4ba528c0ca427522823f1ce`. O workflow `.github/workflows/ci.yml` prevê Go build/vet/test, cross-compile e Gradle, mas não retornou run/status para o HEAD; teste novo sem execução confirmada. A leitura end-to-end com Source real segue obrigatória. Nenhum dado, migration, banco, backup ou integração AniList/MAL/MangaBaka foi alterado.


## DOC-2027-01-02-033 — Fixture de regressão cruzando idiomas (02/01/2027)

O teste `TestOwnKeepsChapterSourceAfterFallbackWasRemembered` foi fortalecido: a Source alternativa `src.b` agora recebe `lang='pt_BR'`, enquanto a Source original permanece EN. O teste primeiro força o fallback genérico a selecionar a Source de outro idioma e depois confirma que `Serving.Own` devolve exclusivamente a Source do chapter row original. Isso torna explícito o caso que a query atual `ListChapterAlternates` permitia.

Commit de teste Tsunagu `7fa4ab884e339a93de466ef2245fcf4f21e01854`; HEAD da branch no momento deste registro. O teste ainda não foi executado: não há workflow run/status de push exposto pelo GitHub para esse SHA e não foi possível clonar o repositório no ambiente desta sessão. Não declarar CI verde. A correção de produção permanece nos commits pais `0cef187bdeafa13b0087feb9a608a623ca1d0488` / `d08404026996b201d060ec2be80b83fb0ffcf7b0` e está limitada ao leitor manga/novel; o fallback genérico e o caminho de vídeo não foram alterados.


## DOC-2027-01-02-035 — Moku consome consulta de capítulo/Source exata (02/01/2027)

Nenhuma alteração de código Tsunagu ocorreu nesta continuação; HEAD segue `099a273344e4d2dd8c5bb333dd8b35abd372571a`. Moku passa a usar o schema já existente: `chapter(id)` retorna `Chapter.sourceId`; `Media.sources` identifica a Source persistida; `chapters(mediaId, extensionId, externalId)` devolve somente o inventário daquela Source. O frontend valida `mediaId + sourceId + chapterId`, mantém snapshot temporário sem fusão no inventário ativo e permite fallback para capítulo único somente quando há download local e a Source está indisponível. O leitor usa esse mesmo sourceId para o cabeçalho/idioma; nenhuma migration ou alteração GraphQL foi necessária.

O workflow integrado Moku run `53292870981` fixou o Tsunagu SHA exato `099a273344e4d2dd8c5bb333dd8b35abd372571a` e concluiu success: `go build ./...`, `go vet ./...`, `go test ./...`, cross-compilação Windows/Darwin/Linux amd64/arm64 e Gradle Sandbox. Essa validação executa o teste `TestOwnKeepsChapterSourceAfterFallbackWasRemembered` e a suíte de importação .tachibk, sem usar backup pessoal. Não comprova runtime end-to-end no Windows; esse gate continua manual. Nenhuma integração de provedores de metadados, inclusive AniList/MangaBaka, foi alterada.
