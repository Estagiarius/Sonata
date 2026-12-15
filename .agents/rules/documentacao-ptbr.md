---
description: Regra de documentacao viva em pt-BR para todo codigo Go do tui-workspace
summary: doc.go por pacote, comentarios pt-BR em todo simbolo com RF/RNF, UI ASCII+box drawing (RNF-02), docs atualizados na mesma mudanca
---

# Documentacao Viva em pt-BR

1. Cada pacote possui `doc.go` com comentario de pacote em pt-BR (finalidade, dependencias permitidas, RFs atendidos).
2. Todo simbolo (tipo, funcao, metodo, constante, variavel) tem comentario em pt-BR iniciando pelo nome do simbolo; comentarios `//` aceitam portugues completo com acentos para maxima clareza humana e no `go doc`.
3. Comentarios referenciam requisitos (`RF-*`, `RNF-*`) da `docs/especificacao-requisitos-tui-workspace-v2.md`.
4. Strings literais de UI (e qualquer texto renderizado na TUI) obedecem estritamente `RNF-02`: somente ASCII imprimivel (`0x20`..`0x7E`), `\n`, `\t`, Box-Drawing (`U+2500`..`U+257F`) e Block Elements (`U+2580`..`U+259F`). Sem acentos na UI, sem emojis e sem Nerd Fonts.
5. Os guias tecnicos vivos devem ser atualizados na mesma mudanca que altera arquitetura, fluxos, esquema de dados, configuracao ou rastreabilidade: `docs/ARQUITETURA.md`, `docs/MODULOS-E-FLUXOS.md`, `docs/SEGURANCA-E-DADOS.md`, `docs/MAPA-DO-CODIGO.md`, `docs/MANUAL-CONFIGURACAO.md`, alem de `doc.go`, `README.md` e `AGENTS.md`.
6. Verificacao: `go vet ./...` e `for pkg in $(go list ./...); do go doc "$pkg" | head -n 5; done` devem exibir a documentacao sem erros.
