# Manual de Configuração do Sistema (`tui-workspace` / Sonata)

Guia prático para compilar, configurar, personalizar e operar o **TUI All-in-One Workspace** em ambientes Linux locais (`tty1`–`tty7`), sessões remotas via **SSH** e multiplexadores (`tmux` / `screen`).

> Todos os caminhos, flags, variáveis de ambiente e parâmetros abaixo correspondem exatamente ao comportamento implementado em [cmd/workspace/main.go](../cmd/workspace/main.go), [internal/ui/theme.go](../internal/ui/theme.go) e [internal/infra/](../internal/infra/db/sqlcipher.go).

---

## 1. Visão Geral e Requisitos Mínimos

- **Sistema operacional alvo:** Linux (consoles virtuais `tty1`–`tty7`, sessões SSH, `tmux`, `screen` ou emuladores gráficos de terminal).
- **Dependências em tempo de execução:** **nenhuma obrigatória**. O binário final é compilado em Go puro (`CGO_ENABLED=0`, estaticamente linkado), sem dependência de servidor gráfico (X11/Wayland), fontes Nerd Fonts ou bibliotecas C externas.
- **Para compilar a partir do código-fonte:** Go `1.24+` (o `go.mod` utiliza `go 1.26.0`, gerenciado automaticamente pela toolchain do Go).
- **Resolução mínima recomendada:** `80x24` colunas (modo completo otimizado a partir de `100x30`, com adaptação dinâmica via sinal `SIGWINCH`).

---

## 2. Compilação, Instalação e Verificação Inicial

### 2.1 Obter o código e compilar binário estático

```bash
git clone https://github.com/Estagiarius/Sonata.git
cd Sonata

# Compilação estática Pure-Go (sem CGO)
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/tui-workspace ./cmd/workspace
```

### 2.2 Instalar no `PATH` do usuário ou do sistema

Para executar o comando `tui-workspace` de qualquer pasta:

```bash
# Opção A: apenas para o usuário atual (recomendado)
mkdir -p ~/.local/bin
install -m 0755 bin/tui-workspace ~/.local/bin/tui-workspace

# Certifique-se de que ~/.local/bin está no PATH (ex.: ~/.bashrc ou ~/.zshrc)
export PATH="$HOME/.local/bin:$PATH"

# Opção B: para todos os usuários do sistema
sudo install -m 0755 bin/tui-workspace /usr/local/bin/tui-workspace
```

### 2.3 Teste rápido sem alterar seus dados (`--dry-run-ui`)

Antes de abrir a interface interativa, valide a renderização das 7 abas, a regra `RNF-02` e a detecção de perfil de terminal usando diretórios temporários isolados:

```bash
# Testar com o terminal atual (TrueColor ou ANSI 16 conforme ambiente)
tui-workspace --dry-run-ui

# Simular TTY puro do kernel Linux (16 cores ANSI)
TERM=linux COLORTERM="" tui-workspace --dry-run-ui
```

A saída esperada encerra com `TUI-WORKSPACE DRY-RUN OK` e imprime o painel inicial (`100x30`) sem erros.

### 2.4 Navegação entre Telas e Atalhos Essenciais

O rodapé da TUI exibe de forma permanente a dica `Alt+1..7/0 Abas/Voltar` (além dos atalhos locais da tela atual). Para a lista exaustiva de atalhos de cada módulo, consulte também `docs/MODULOS-E-FLUXOS.md`.

**Troca entre os 7 módulos (preservando estado):**

| Atalho | Alternativo (TTY/SSH) | Ação |
| :--- | :--- | :--- |
| `Alt+1` .. `Alt+7` | `Esc` seguido de `1`..`7` | Ir diretamente para o módulo desejado (`1` Início, `2` Calendário, `3` Arquivos, `4` Saúde/PSI, `5` Docência, `6` Programação, `7` TDAH) |
| `F9` / `F10` | — | Aba anterior / Próxima aba (circular) |
| `Alt+0` / `F12` | `Esc` seguido de `0` | **Voltar para a última aba visitada** (toggle rápido entre duas telas) |
| `Ctrl+K` | — | Paleta de Comandos e Busca Global (também salta para qualquer módulo) |
| `Ctrl+Space` | `Ctrl+@` | Captura Rápida TDAH sem sair da tela atual |
| `F11` / `Ctrl+F` | — | Alternar Modo Túnel (foco único) |
| `?` | — | Abrir/fechar ajuda global com atalhos do módulo atual |
| `Ctrl+Q` / `Ctrl+C` | — | Encerrar aplicação trancando o Cofre Clínico |

**Retornar e navegar dentro de uma mesma tela:**

| Tecla | Ação |
| :--- | :--- |
| `Esc` | Fecha modais, cancela edição, sai do Modo Túnel e volta de **Saúde Pessoal** ao **Cofre Clínico** (`Alt+4`) |
| `Backspace` / `h` / `←` | No módulo **Arquivos (`Alt+3`)**, sobe ao diretório pai ou fecha o *Preview* |
| `Tab` / `Shift+Tab` | Alterna entre painéis, quadrantes ou campos de formulário |
| `1`..`4` / `1`..`3` / `d`/`w`/`m` | Alterna sub-abas em **Docência (`Alt+5`)**, **Programação (`Alt+6`)** e visões em **Calendário (`Alt+2`)** |

---

## 3. Flags de CLI, Diretórios XDG e Variáveis de Ambiente

### 3.1 Flags de linha de comando

Todas as flags aceitas por `tui-workspace` (em `cmd/workspace/main.go`):

| Flag | Valor Padrão | Finalidade |
| :--- | :--- | :--- |
| `--dry-run-ui` | `false` | Renderiza as 7 abas em `80x24` e `100x30`, valida `RNF-02`, imprime diagnóstico e encerra usando diretórios temporários (se `--data-dir`/`--config-dir` não forem passados). |
| `--data-dir` | `$XDG_DATA_HOME/tui-workspace` (ou `~/.local/share/tui-workspace`) | Diretório onde ficam `core.db` (e arquivos `-wal`/`-shm`) e o subdiretório `exports/` (`.ics`). |
| `--config-dir` | `$XDG_CONFIG_HOME/tui-workspace` (ou `~/.config/tui-workspace`) | Diretório onde reside o arquivo de tema `theme.toml`. |
| `--vault-path` | `/mnt/cofre_clinico` | Ponto de montagem esperado para o disco secundário do Cofre Clínico (`clinica.db`). |
| `--ollama-url` | `http://localhost:11434` | Endereço base da API REST local do Ollama. |

### 3.2 Estrutura padrão de diretórios criados

Na primeira execução interativa, a aplicação cria automaticamente (sem exigir configuração manual):

```text
~/.config/tui-workspace/
└── theme.toml                  # Copiado do tema padrão embutido ("Calm Focus")

~/.local/share/tui-workspace/
├── core.db                     # Banco SQLite operacional (modo WAL)
├── core.db-wal                 # Write-Ahead Log (enquanto houver transações pendentes)
├── core.db-shm                 # Memória compartilhada do WAL
└── exports/                    # Arquivos .ics exportados pelo módulo Calendário

/mnt/cofre_clinico/             # Volume externo opcional e isolado (módulo Saúde & PSI)
└── clinica.db                  # Criado apenas quando montado em disco separado e desbloqueado
```

> **Dica de múltiplos perfis:** usando `--data-dir` e `--config-dir`, é possível manter perfis isolados (ex.: ambiente de testes ou semestre de testes):
> ```bash
> tui-workspace --data-dir ~/tmp/tui-test-data --config-dir ~/tmp/tui-test-cfg
> ```

### 3.3 Variáveis de ambiente reconhecidas

| Variável | Uso no Sistema | Exemplo |
| :--- | :--- | :--- |
| `XDG_CONFIG_HOME` | Altera a base de configuração (`$XDG_CONFIG_HOME/tui-workspace/theme.toml`). | `export XDG_CONFIG_HOME="$HOME/.config"` |
| `XDG_DATA_HOME` | Altera a base de dados não clínicos (`$XDG_DATA_HOME/tui-workspace/core.db`). | `export XDG_DATA_HOME="$HOME/.local/share"` |
| `TERM` | Detecta consoles limitados (`linux`, `dumb` ou vazio forçam 16 cores ANSI). | `TERM=tmux-256color` |
| `COLORTERM` | Habilita TrueColor 24-bit quando igual a `truecolor` ou `24bit` (fora de `TERM=linux`/`dumb`). | `COLORTERM=truecolor` |
| `EDITOR` | Editor externo aberto com a tecla `o` no módulo Programação (`tea.ExecProcess`). Editores compatíveis (`vi`, `vim`, `nvim`, `nano`, `emacs`, `hx`, `helix`, `micro`) recebem `+<linha>` automaticamente quando há arquivo/linha no snapshot. | `export EDITOR="nvim"` |

### 3.4 Importância do diretório atual (`pwd`) ao iniciar

O diretório onde você executa `tui-workspace` define dois comportamentos iniciais:

1. **Módulo Arquivos (`Alt+3`):** ambos os painéis abrem inicialmente no diretório atual (`pwd`).
2. **Módulo Programação (`Alt+6`):** a aba **Repositórios Git** escaneia automaticamente o diretório atual até **2 níveis de profundidade** buscando repositórios `.git`.

Para abrir o workspace sempre apontando para sua pasta de projetos, crie um alias ou script wrapper:

```bash
# Exemplo em ~/.bashrc ou ~/.zshrc
alias workspace='(cd ~/projetos && tui-workspace)'
```

---

## 4. Personalização Visual (`theme.toml`), TTY Puro, SSH e `tmux`

### 4.1 Arquivo `~/.config/tui-workspace/theme.toml`

Se o arquivo não existir, o sistema o cria automaticamente a partir de [configs/theme.default.toml](../configs/theme.default.toml) (*"Calm Focus"*). Se você editar apenas alguns campos, os campos omitidos recebem fallback automático do padrão embutido (`mergePalette`).

Conteúdo completo com os valores padrão:

```toml
[meta]
name = "Calm Focus"
fallback_16_colors = true   # true = alterna automaticamente para [palette.ansi16] em TTYs/terminais sem TrueColor
max_reading_width = 78      # Largura máxima editorial (colunas) do ZenView

[palette.truecolor]
bg_base = "#181825"         # Fundo principal
bg_surface = "#242436"      # Fundo de seleções e modais
border_muted = "#45475A"    # Borda de cards inativos
border_focus = "#B4BEFE"    # Borda de card focado
text_primary = "#CDD6F4"    # Texto principal
text_secondary = "#A6ADC8"  # Subtítulos, datas e rótulos
text_muted = "#6C7086"      # Placeholders e atalhos secundários
ctx_psi = "#A6E3A1"         # Contexto Saúde & Psicologia [PSI]
ctx_doc = "#89B4FA"         # Contexto Docência [DOC]
ctx_dev = "#FAB387"         # Contexto Programação [DEV]
ctx_tdah = "#CBA6F7"        # Contexto TDAH / Foco [FOCO]
ctx_files = "#94E2D5"       # Contexto Arquivos [ARQ]
state_ok = "#A6E3A1"        # Sucesso / online
state_warn = "#F9E2AF"      # Alerta / sobrecarga / tarefa zumbi
state_err = "#F38BA8"       # Erro / bloqueio clínico
state_ai = "#F5C2E7"        # Resposta / processamento Ollama

[palette.ansi16]
bg_base = "0"
bg_surface = "8"
border_muted = "8"
border_focus = "12"
text_primary = "15"
text_secondary = "7"
text_muted = "8"
ctx_psi = "10"
ctx_doc = "12"
ctx_dev = "11"
ctx_tdah = "13"
ctx_files = "14"
state_ok = "2"
state_warn = "3"
state_err = "1"
state_ai = "13"

[borders]
inactive = "rounded"
active = "double"
modal = "double"
```

> **Nota técnica:** a seção `[borders]` preserva o esquema de configuração do `theme.toml` com fallback para os padrões acima, enquanto os widgets (`Card` e `Modal`) renderizam diretamente bordas Box-Drawing fixas (`╭─╮` para painel inativo e `╔═╗` para painel focado/modal) garantindo conformidade estrita com `RNF-02`. Para testar suas alterações de cor sem abrir sessões interativas, execute `tui-workspace --dry-run-ui` após editar `theme.toml`.

### 4.2 Regras de detecção TrueColor vs. ANSI 16 (`DetectANSI16`)

Quando `fallback_16_colors = true` (recomendado):

- Se `TERM` for `linux` (consoles virtuais `tty1`–`tty7`), `dumb` ou vazio (`""`), o sistema **sempre** usa a paleta `ANSI 16`, mesmo que `COLORTERM` esteja definido.
- Em qualquer outro terminal (`xterm-256color`, `tmux-256color`, `alacritty`, `kitty`, `wezterm`, etc.), o sistema usa **TrueColor** somente se `COLORTERM` for `truecolor` ou `24bit`; caso contrário, degrada com segurança para `ANSI 16`.
- Definir `fallback_16_colors = false` força `TrueColor` em qualquer ambiente (não recomendado se você acessa via TTY puro).

### 4.3 Configuração recomendada para `tmux` e TTY puro

Adicione ao `~/.tmux.conf` para preservar TrueColor via SSH, cópia de snippets via OSC 52 e resposta instantânea para teclas `Esc`+dígito / `Alt+1..7`:

```tmux
# Suporte a 256 cores e TrueColor dentro do tmux
set -g default-terminal "tmux-256color"
set -as terminal-features ",*:RGB"

# Reduz atraso da tecla Esc (crucial para Alt+1..7 e Esc+1..7)
set -sg escape-time 10

# Permite clipboard remoto via OSC 52 no módulo Programação
set -g set-clipboard on
```

Em consoles TTY Linux (`tty1`–`tty7`) onde `Alt+número` ou `Ctrl+Space` possam ser interceptados pelo kernel/keymap:

- **Trocar abas:** use `F9` (anterior) / `F10` (próxima) ou pressione `Esc` seguido rapidamente de `1`..`7`.
- **Voltar à última aba visitada:** use `Alt+0`, `F12` ou `Esc` seguido rapidamente de `0`.
- **Captura Rápida TDAH:** `Ctrl+Space` ou `Ctrl+@` (código NUL padrão de TTY).

---

## 5. Configuração do Cofre Clínico (`/mnt/cofre_clinico` — Saúde & Psicologia)

Por exigência de sigilo (`RF-PSI-01` a `RF-PSI-06`), os dados clínicos de pacientes e evoluções **nunca** são armazenados em `~/.local/share/tui-workspace/core.db`.

### 5.1 Regra de isolamento físico (`MountGuard`)

Ao abrir ou acessar o módulo `health_psi` (`Alt+4`), o sistema lê `/proc/mounts` e verifica se `/mnt/cofre_clinico` (ou o caminho passado em `--vault-path`):

1. Está listado como ponto de montagem ativo; **e**
2. Pertence a um **dispositivo de bloco distinto** do sistema de arquivos raiz `/`.

Se você apenas criar uma pasta comum `mkdir /mnt/cofre_clinico` no mesmo disco da raiz `/`, o cofre permanecerá bloqueado com status `[NO-DISK]` (`SAME_DEVICE`) por segurança. Enquanto estiver sem disco, o submódulo **Saúde Pessoal** (sono, energia, humor e medicações em `core.db`) continua funcionando normalmente.

### 5.2 Preparando um pendrive ou partição criptografada com LUKS (Produção)

Substitua `/dev/sdXN` pela partição dedicada do seu dispositivo externo (confira antes com `lsblk` para não formatar o disco errado):

```bash
# 1. Inicializar volume LUKS2 na partição externa (APAGA TODOS OS DADOS da partição)
sudo cryptsetup luksFormat /dev/sdXN

# 2. Abrir o contêiner criptografado como "cofre_clinico"
sudo cryptsetup open /dev/sdXN cofre_clinico

# 3. Formatar o dispositivo mapeado (/dev/mapper/cofre_clinico)
sudo mkfs.ext4 -L COFRE_CLINICO /dev/mapper/cofre_clinico

# 4. Criar o ponto de montagem e montar
sudo mkdir -p /mnt/cofre_clinico
sudo mount /dev/mapper/cofre_clinico /mnt/cofre_clinico

# 5. Garantir permissão de escrita apenas ao seu usuário
sudo chown "$USER":"$USER" /mnt/cofre_clinico
chmod 0700 /mnt/cofre_clinico
```

Nas sessões futuras do dia a dia, basta conectar o disco externo e montar (ou usar o modal `D` no módulo Arquivos se montável via `udisksctl`):

```bash
sudo cryptsetup open /dev/sdXN cofre_clinico && sudo mount /dev/mapper/cofre_clinico /mnt/cofre_clinico
```

### 5.3 Primeiro desbloqueio e segurança em memória

1. Acesse a aba `Alt+4` (`SAUDE & PSICOLOGIA`). O cabeçalho exibirá `Cofre: [LOCK]` quando o volume externo estiver corretamente montado.
2. Digite a **senha mestre** desejada e pressione `Enter`.
3. Na primeira vez que `clinica.db` for inicializado dentro do volume:
   - Um salt aleatório de 16 bytes é gerado.
   - A chave de 256 bits é derivada com **Argon2id** (`time=3`, `memory=64 MiB`, `threads=4`).
   - Todos os campos sensíveis (`code_alias`, `status`, `session_date`, `attendance`, `encrypted_evolution_md`) passam a ser cifrados individualmente com **AES-256-GCM** (nonce aleatório de 12 bytes por valor).
   - O verificador `"TUI_CLINICAL_VAULT_V1"` valida a senha nos desbloqueios seguintes.
4. **Trancamento automático e limpeza de RAM:**
   - Após **5 minutos** sem atividade na aba clínica, o cofre tranca automaticamente (`Auto-Lock`).
   - Pressione `Ctrl+L` a qualquer momento dentro da aba para trancar manualmente.
   - Ao sair com `Ctrl+C` ou `Ctrl+Q`, `Lock()` é invocado automaticamente, zerando a chave da memória RAM e fechando `clinica.db`.

Ao encerrar o expediente clínico, desmonte e feche o volume LUKS:

```bash
sudo umount /mnt/cofre_clinico && sudo cryptsetup close cofre_clinico
```

### 5.4 Apenas para testes locais (imagem loopback)

Se você ainda não está com o pendrive em mãos e deseja apenas testar o fluxo do módulo `health_psi` em laboratório (nunca use em máquina sem criptografia de disco completo para dados reais):

```bash
truncate -s 64M /tmp/cofre_teste.img
mkfs.ext4 -F /tmp/cofre_teste.img
sudo mkdir -p /mnt/cofre_clinico
sudo mount -o loop /tmp/cofre_teste.img /mnt/cofre_clinico
sudo chown "$USER":"$USER" /mnt/cofre_clinico
```

### 5.5 Garantia da Barreira de Privacidade (`RF-PSI-06`)

Mesmo com o cofre destrancado:
- O módulo `health_psi` não recebe referência ao `SearchRegistry` (`Ctrl+K`) nem ao `AIService` (Ollama).
- O `SQLiteStore` rejeita indexações oriundas de `ModHealthPsi` ou caminhos internos a `/mnt/cofre_clinico`.
- O cliente Ollama bloqueia explicitamente qualquer chamada com `CallerModule == ModHealthPsi` retornando erro de violação de privacidade antes de abrir conexão HTTP.

---

## 6. Configuração da IA Local com Ollama (Docência e TDAH)

Os módulos **Docência (`Alt+5`)** e **TDAH (`Alt+7`)** integram-se opcionalmente a uma instância local do Ollama sem enviar dados para a nuvem.

### 6.1 Instalação e inicialização do serviço

```bash
# Instalar Ollama (Linux) conforme documentação oficial ou gerenciador da distro
curl -fsSL https://ollama.com/install.sh | sh

# Habilitar serviço systemd (ou iniciar manualmente em outra janela com `ollama serve`)
sudo systemctl enable --now ollama
```

### 6.2 Baixar os modelos padrão esperados

Por padrão ([internal/infra/ollama/client.go](../internal/infra/ollama/client.go)), o cliente utiliza:

- **Modelo de geração (`DefaultModel`):** `llama3` (usado para rascunhos pedagógicos, rubricas, questões e decomposição de tarefas TDAH).
- **Modelo de embeddings (`DefaultEmbedModel`):** `nomic-embed-text` (usado no RAG híbrido do módulo Docência).

```bash
ollama pull llama3
ollama pull nomic-embed-text

# Verificar se a API responde localmente
curl -s http://localhost:11434/api/tags
```

Na aba **Docência (`Alt+5`)**, pressione **`M`** para alternar entre quaisquer outros modelos instalados localmente retornados por `/api/tags`.

### 6.3 Usando outra porta ou host local

Se o Ollama rodar em outra porta ou máquina da sua LAN confiável:

```bash
tui-workspace --ollama-url http://127.0.0.1:11435
```

### 6.4 Degradação graciosa quando offline (`RNF-06`)

A sonda de disponibilidade usa timeout curto (`500ms`) para não atrasar a abertura da TUI (`< 200ms`). Se o Ollama estiver desligado (`Ollama: off` no cabeçalho):

- Nenhuma tela trava ou fecha.
- **Docência:** a busca RAG opera em modo **lexical local** sobre planos e materiais em `core.db`.
- **TDAH:** a decomposição em micro-passos usa o gerador determinístico local de fallback (`localMicroSteps`).

---

## 7. Utilitários Externos Opcionais do Sistema Linux

Todas as ferramentas abaixo são **opcionais**. Quando ausentes, o módulo correspondente degrada graciosamente exibindo aviso discreto na barra de status:

| Utilitário | Módulo(s) | Finalidade | Pacote (Debian/Ubuntu) | Pacote (Arch Linux) | Comportamento se ausente |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `git` | Programação (`Alt+6`) | Detecta branch no *Context Snapshot* e lê `git status` dos repositórios. | `git` | `git` | Exibe erro discreto ao escanear/detectar branch; Kanban/snippets seguem normais. |
| `pdftotext` | Arquivos (`Alt+3`) | Extrai texto bruto de arquivos `.pdf` no painel de *Preview*. | `poppler-utils` | `poppler` | Exibe aviso de utilitário indisponível no preview de PDF. |
| `lsblk` | Arquivos (`Alt+3`) | Lista dispositivos de bloco e uso de espaço (`lsblk -J`). | `util-linux` | `util-linux` | Faz fallback automático lendo `/proc/mounts` + `statfs`. |
| `udisksctl` | Arquivos (`Alt+3`) | Monta e desmonta partições pelo modal de Discos sem `sudo`. | `udisks2` | `udisks2` | Mantém listagem de discos apenas em leitura com aviso discreto. |
| `man` | Programação (`Alt+6`) | Consulta páginas de manual do sistema na sub-aba Manuais. | `man-db` | `man-db` | Mantém disponíveis os *cheat sheets* offline embutidos. |
| `tldr` | Programação (`Alt+6`) | Consulta resumos práticos de comandos CLI na sub-aba Manuais. | `tealdeer` ou `tldr` | `tealdeer` ou `tldr` | Usa apenas `man` e os *cheat sheets* embutidos (Git, Linux/Bash, SQL, Go, Python). |
| `wl-copy` / `xclip` | Programação (`Alt+6`) | Copia snippets diretamente para o clipboard Wayland (`wl-copy`) ou X11 (`xclip`). | `wl-clipboard` / `xclip` | `wl-clipboard` / `xclip` | Emite sequência de terminal **OSC 52** automaticamente (ideal via SSH). |
| `$EDITOR` | Programação (`Alt+6`) | Abre arquivos/repositórios no editor (`o`), suspendendo e retomando a TUI. | `neovim` / `vim` / `nano` | `neovim` / `vim` / `nano` | Exibe mensagem `Variavel $EDITOR nao configurada` sem erro fatal. |

Instalação rápida de todos os recomendados em Debian/Ubuntu:

```bash
sudo apt-get update && sudo apt-get install -y \
  git poppler-utils util-linux udisks2 man-db tealdeer wl-clipboard xclip neovim
```

Em Arch Linux:

```bash
sudo pacman -S --needed \
  git poppler util-linux udisks2 man-db tealdeer wl-clipboard xclip neovim
```

---

## 8. Parâmetros Operacionais Padrão e Backup (`RNF-08`)

### 8.1 Parâmetros padrão configurados na composição (`cmd/workspace/main.go`)

Estes parâmetros operacionais são inicializados com valores ergonômicos padrão em `buildWorkspace` e podem ser adaptados no código antes da compilação caso você queira alterá-los permanentemente:

| Parâmetro | Padrão Atual | Onde Ajustar / Alternar |
| :--- | :--- | :--- |
| Teto diário de carga (Calendário) | `8.0h` | `DailyLimitHours` em `cmd/workspace/main.go` |
| Margem de transição entre contextos | `15 min` | `TransitionMinutes` em `cmd/workspace/main.go` |
| Ciclos Pomodoro (TDAH) | `25 min` foco / `5 min` pausa | `FocusMinutes`/`BreakMinutes` em `main.go`; alterne `25/5` <-> `50/10` em tempo de execução com **`c`** na aba `Alt+7` |
| Campainha de fim de ciclo Pomodoro | `\a` (ASCII BEL) | Configurado no emulador de terminal / console (`bell-style`) |
| Auto-lock do Cofre Clínico | `5 min` | `DefaultAutoLockDuration` em `internal/infra/vault/guard.go` |
| Seed inicial (primeiro boot) | 4 rotinas TDAH + exemplo acadêmico | `SeedDefaultsIfEmpty` em `internal/infra/db/sqlite.go` (executado apenas se tabelas vazias) |

### 8.2 Backup seguro e versionamento (`RNF-08`)

Como o banco `core.db` utiliza modo **WAL** (`journal_mode=WAL`), **não copie o arquivo `core.db` isoladamente enquanto o `tui-workspace` estiver aberto** (alterações recentes podem estar em `core.db-wal`).

- **Opção 1 (com a TUI fechada):** copie toda a pasta `~/.local/share/tui-workspace/` e `~/.config/tui-workspace/`.
- **Opção 2 (backup consistente a quente via SQLite CLI):**

```bash
mkdir -p ~/backups/tui-workspace
sqlite3 ~/.local/share/tui-workspace/core.db ".backup '$HOME/backups/tui-workspace/core-$(date +%F).db'"
cp ~/.config/tui-workspace/theme.toml ~/backups/tui-workspace/theme.toml
```

> **Regra de segurança clínica:** **nunca** inclua `/mnt/cofre_clinico/clinica.db` em repositórios Git comuns ou sincronizações em nuvem sem controle explícito. Faça backup do volume clínico exclusivamente em outra mídia criptografada.

---

## 9. Solução de Problemas (Troubleshooting)

| Sintoma | Causa Provável | Solução |
| :--- | :--- | :--- |
| Header mostra `Cofre: [NO-DISK]` mesmo com `/mnt/cofre_clinico` existente | A pasta `/mnt/cofre_clinico` está no mesmo disco/partição de `/` ou o pendrive LUKS não foi montado. | Monte um dispositivo externo separado em `/mnt/cofre_clinico` (ver Seção 5.2) ou aponte `--vault-path` para o ponto de montagem correto. |
| Cores chapadas ou diferentes via SSH no emulador moderno | `COLORTERM` não está exportado como `truecolor` ou `TERM` está como `linux`/`dumb`. | Exporte `export COLORTERM=truecolor` e `export TERM=xterm-256color` (ou configure `tmux` conforme Seção 4.3). |
| Caracteres estranhos no TTY puro | Tema ou ambiente alterado manualmente, ou texto vindo de terminal incompatível. | Verifique se `TERM=linux` e `fallback_16_colors = true` no `theme.toml`; valide executando `TERM=linux COLORTERM="" tui-workspace --dry-run-ui`. |
| `Alt+1..7` não troca de aba no TTY Linux ou via SSH | Captura de `Alt` pelo desktop/emulador ou `escape-time` alto no `tmux`. | Use **`F9` / `F10`** (`Alt+0` / **`F12`** para voltar à última aba) ou **`Esc` seguido do número `0`..`7`**; no `tmux`, configure `set -sg escape-time 10`. |
| `Ctrl+Space` não abre a Captura Rápida TDAH | Atalho interceptado pelo gerenciador de janelas/IME (ex.: IBus/Fcitx). | Use **`Ctrl+@`** (equivalente ASCII NUL) ou libere `Ctrl+Space` nas preferências do IME. |
| Header mostra `Ollama: off` com Ollama instalado | Serviço `ollama` parado ou escutando em outra porta/endereço. | Rode `systemctl start ollama` (ou `ollama serve`) e teste `curl http://localhost:11434/api/tags`; ajuste `--ollama-url` se necessário. |
| Tecla `o` em Programação avisa `$EDITOR nao configurado` | Variável `EDITOR` vazia ou binário fora do `PATH`. | Defina `export EDITOR=nvim` (ou `vim`, `nano`, `hx`) no perfil do shell (`~/.bashrc`/`~/.zshrc`). |
| Preview de PDF ou montagem de disco falha | `pdftotext` ou `udisksctl` não instalado no sistema. | Instale `poppler-utils` (`pdftotext`) e `udisks2` (`udisksctl`) conforme a Seção 7. |
