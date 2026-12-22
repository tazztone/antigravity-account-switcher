# Antigravity Account Switcher

[English](README.md) | [Português (Brasil)](README.pt-BR.md)

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go Version](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go)](https://go.dev/)
[![CI Status](https://github.com/Muriel-Gasparini/antigravity-account-switcher/actions/workflows/ci.yml/badge.svg)](https://github.com/Muriel-Gasparini/antigravity-account-switcher/actions)
[![CodeRabbit Pull Request Reviews](https://img.shields.io/coderabbit/prs/github/Muriel-Gasparini/antigravity-account-switcher?utm_source=oss&utm_medium=github&utm_campaign=Muriel-Gasparini%2Fantigravity-account-switcher&labelColor=171717&color=FF570A&link=https%3A%2F%2Fcoderabbit.ai&label=CodeRabbit+Reviews)](https://coderabbit.ai)

Gerenciamento automático de pool de contas, monitoramento de cotas em tempo real e failover transparente em erros HTTP 429 para o **Google Antigravity IDE**, **Antigravity 2.0** e CLI (`agy`).

---

## O que é o Antigravity e por que esta ferramenta é necessária?

O Google Antigravity disponibiliza diferentes superfícies de desenvolvimento conectadas ao Google Cloud Code PA:
- **Antigravity IDE**: Editor de código standalone com foco em IA (baseado em fork do VS Code / VSCodium, binário `antigravity-ide`).
- **Antigravity 2.0**: Aplicativo desktop standalone de orquestração de agentes (baseado em Electron, binário `antigravity`).
- **Antigravity CLI**: Interface de linha de comando no terminal (`agy`).

Ao trabalhar intensamente em qualquer uma dessas superfícies, é muito comum atingir os limites de requisições (`HTTP 429 RESOURCE_EXHAUSTED` ou a janela deslizante de 5 horas de cota) nos modelos Claude, GPT e Gemini.

O **Antigravity Account Switcher** roda como um supervisor local transparente e de alta performance que intercepta as requisições ao Google Cloud Code PA. Quando a conta ativa esgota sua cota, o switcher **alterna instantaneamente para a próxima conta disponível no seu pool e repete a requisição em memória** — sem interromper o raciocínio do agente, sem quebrar os streams de resposta e sem gerar erros na interface.

---

## Instalando o Google Antigravity 2.0 no Linux

> [!IMPORTANT]
> **O Google Antigravity 2.0 NÃO é distribuído via gerenciadores de pacotes (`apt`, `snap`, `dnf`, `pacman` ou `flatpak`).**  
> O Google disponibiliza a aplicação diretamente como um arquivo `.tar.gz` contendo o binário executável e as bibliotecas necessárias.

No Linux, programas distribuídos dessa forma devem ser instalados ou na **Pasta de Usuário XDG** (recomendado, não exige root nem `sudo`) ou na **Pasta do Sistema `/opt`** (requer privilégios de administrador).

### Opção 1: Instalação de Usuário (Recomendada — Sem necessidade de `sudo`)

Essa opção segue a especificação **Linux XDG Base Directory** (`~/.local/share/` e `~/.local/bin/`). Ela não afeta outros usuários da máquina nem arquivos do sistema operacional:

```bash
# 1. Cria a pasta da aplicação
mkdir -p ~/.local/share/antigravity

# 2. Descompacta o arquivo baixado do Google
tar -xzf ~/Downloads/Antigravity-linux-x64.tar.gz -C ~/.local/share/antigravity --strip-components=1

# 3. Garante permissão de execução no binário
chmod +x ~/.local/share/antigravity/antigravity

# 4. Cria o atalho em ~/.local/bin (já presente no PATH das principais distribuições Linux)
mkdir -p ~/.local/bin
ln -sf ~/.local/share/antigravity/antigravity ~/.local/bin/antigravity
```

### Opção 2: Instalação no Sistema (Requer `sudo` / Padrão FHS)

Segue o padrão **Filesystem Hierarchy Standard (FHS)** para softwares de terceiros em `/opt`:

```bash
# 1. Cria a pasta no sistema
sudo mkdir -p /opt/antigravity

# 2. Descompacta o arquivo
sudo tar -xzf ~/Downloads/Antigravity-linux-x64.tar.gz -C /opt/antigravity --strip-components=1

# 3. Cria o link simbólico global
sudo ln -sf /opt/antigravity/antigravity /usr/local/bin/antigravity
```

---

## Como o Switcher se Conecta ao Antigravity

### Detecção Automática (Zero Configuração)
Se você seguiu qualquer um dos métodos de instalação recomendados acima, **você não precisa configurar nenhum caminho manualmente**.  
Ao executar `antigravity-account-switcher launch`, o switcher busca automaticamente o executável nos caminhos padrão do Linux, priorizando IDEs e aplicativos gráficos antes da CLI:
1. `~/.local/bin/antigravity-ide` ou `~/.local/bin/antigravity`
2. `~/.local/share/antigravity-ide/...` ou `~/.local/share/antigravity/...`
3. `/usr/local/bin/antigravity-ide` ou `/usr/local/bin/antigravity`
4. `/opt/antigravity-ide/...` ou `/opt/antigravity/...`
5. `~/tools/Antigravity-IDE/...` ou `~/tools/Antigravity/...`
6. `~/.local/bin/agy` *(fallback para CLI)*
7. Qualquer comando `antigravity-ide`, `antigravity` ou `agy` presente no `$PATH` do seu sistema

### Configuração de Caminho Personalizado
Caso queira alternar explicitamente entre o Antigravity IDE e o Antigravity 2.0 ou tenha descompactado em outra pasta:

**Método 1: Configuração permanente via CLI (Recomendado)**
```bash
# Para o Antigravity IDE:
antigravity-account-switcher config set antigravity_bin /usr/local/bin/antigravity-ide

# Para o Antigravity 2.0:
antigravity-account-switcher config set antigravity_bin /usr/local/bin/antigravity
```

**Método 2: Variável de Ambiente**
```bash
export ANTIGRAVITY_BIN="/usr/local/bin/antigravity-ide"
```

**Método 3: Flag no momento da execução**
```bash
antigravity-account-switcher launch --bin /usr/local/bin/antigravity-ide
```

---

## Início Rápido (3 Passos)

### 1. Compilar e Instalar o Switcher
```bash
git clone https://github.com/Muriel-Gasparini/antigravity-account-switcher.git
cd antigravity-account-switcher
make install
```
*Compila um único binário estático (sem dependências CGO) e o instala em `~/.local/bin/antigravity-account-switcher`.*

### 2. Cadastrar suas Contas
Autentique uma ou mais contas do Google com fluxo OAuth seguro:
```bash
antigravity-account-switcher add-account
```
*(Se você já possui o Antigravity 2.0 instalado e com login ativo, o switcher importa automaticamente sua conta no primeiro uso!)*

### 3. Iniciar o Antigravity 2.0
```bash
antigravity-account-switcher launch
```
O switcher inicia o proxy em segundo plano, abre o Antigravity 2.0 com variáveis de ambiente isoladas e monitora a saúde das contas. Ao fechar o Antigravity 2.0, o switcher é encerrado automaticamente no mesmo instante.

---

## Integração com o Desktop (GNOME / KDE / XFCE)

Para abrir o Antigravity 2.0 diretamente do menu de aplicativos ou da barra de tarefas/dock do seu Linux:

```bash
antigravity-account-switcher install-desktop
```
Esse comando automaticamente:
- Localiza o binário do Antigravity 2.0 na sua máquina.
- Extrai e configura o ícone oficial da aplicação em `~/.local/share/icons/antigravity.png`.
- Cria o arquivo de atalho `~/.local/share/applications/antigravity.desktop` apontando para `antigravity-account-switcher launch %F`.

Para remover o atalho desktop a qualquer momento:
```bash
antigravity-account-switcher uninstall-desktop
```

---

## Uso com a CLI do Antigravity (`agy`)

Roteie sessões de terminal pelo pool do switcher de duas formas:

### 1. Supervisão Efêmera (`wrap`)
Inicia o proxy e a interface web, executa o `agy` e encerra tudo ao sair (`PR_SET_PDEATHSIG`):
```bash
antigravity-account-switcher wrap --port 1831 -- agy
```

### 2. Daemon Persistente (`serve`) + Wrapper Auto-Inicializável (`agy2`)
Mantém `http://127.0.0.1:1831/` sempre ativo para o painel web entre sessões:

```bash
# Define a porta padrão e inicia o daemon em segundo plano
antigravity-account-switcher config set port 1831
antigravity-account-switcher serve --port 1831

# Para parar o daemon em segundo plano quando desejar
antigravity-account-switcher stop
# Ou especificando a porta caso use uma porta personalizada
antigravity-account-switcher stop --port 1831

# Reinicia com segurança o(s) daemon(s) serve preservando a(s) porta(s) ativa(s)
./scripts/restart.sh        # ou: make restart
# Reinstala o binário e reinicia o(s) daemon(s) serve em execução
./scripts/reinstall.sh --restart  # ou: make reinstall-restart
```

Crie `~/.local/bin/agy2` (inicia o `serve` se estiver parado e define apenas `CLOUD_CODE_URL`):
```bash
#!/usr/bin/env bash
curl -s -m 1 -f http://127.0.0.1:1831/api/status >/dev/null 2>&1 || {
  antigravity-account-switcher serve --port 1831 >/tmp/antigravity-switcher.log 2>&1 &
  sleep 0.3
}
unset HTTP_PROXY HTTPS_PROXY http_proxy https_proxy NO_PROXY no_proxy
export CLOUD_CODE_URL="http://127.0.0.1:1831"
exec agy "$@"
```
*(Torne executável: `chmod +x ~/.local/bin/agy2`)*

> [!NOTE]
> Apenas `CLOUD_CODE_URL` já redireciona as chamadas do Cloud Code para o switcher (failover e telemetria). Omitir `HTTP_PROXY`/`HTTPS_PROXY` é intencional: o handler `CONNECT` do switcher é um túnel TCP bruto sem interceptação TLS, então definir variáveis de proxy globais apenas quebra ferramentas filhas (`curl`, `git`, `gh`, servidores MCP) se o `serve` reiniciar. (`NO_PROXY` e o túnel `CONNECT` continuam relevantes apenas em `launch`/`wrap`.)
> `agy2` e `codium2` podem rodar simultaneamente compartilhando o mesmo daemon `serve` em `http://127.0.0.1:1831`. Use `./scripts/restart.sh` (ou `make restart`) e `./scripts/reinstall.sh --restart` (ou `make reinstall-restart`) para reiniciar o daemon sem precisar reiniciar o VSCodium ou o `agy`.

---

## Usando com a Extensão do VSCodium / VS Code (`codium2`)

Se você usa a extensão oficial [Antigravity para VS Code / VSCodium](https://antigravity.google/docs/ide/extensions/vscode/):

### 1. Isolar Terminais Integrados (`agy` Direto e Internet)
Garanta que o `agy` comum e comandos no terminal do editor continuem diretos (sem herdar `CLOUD_CODE_URL` — ou variáveis de proxy caso também use `launch`/`wrap`) adicionando ao `~/.config/VSCodium/User/settings.json` (ou `settings.json` do Code):

```json
  "terminal.integrated.env.linux": {
    "HTTP_PROXY": null,
    "HTTPS_PROXY": null,
    "http_proxy": null,
    "https_proxy": null,
    "ALL_PROXY": null,
    "all_proxy": null,
    "CLOUD_CODE_URL": null
  }
```

### 2. Wrapper com Inicialização Automática (`codium2`)
Crie `~/.local/bin/codium2` (inicia o `serve` se estiver parado e define apenas `CLOUD_CODE_URL` para o backend da extensão, sem `HTTP(S)_PROXY`):

```bash
#!/usr/bin/env bash
curl -s -m 1 -f http://127.0.0.1:1831/api/status >/dev/null 2>&1 || {
  antigravity-account-switcher serve --port 1831 >/tmp/antigravity-switcher.log 2>&1 &
  sleep 0.3
}
unset HTTP_PROXY HTTPS_PROXY http_proxy https_proxy NO_PROXY no_proxy
export CLOUD_CODE_URL="http://127.0.0.1:1831"
exec codium "$@"
```
*(Torne executável: `chmod +x ~/.local/bin/codium2`)*

### 3. Atalho de Aplicativo Desktop (`com.visualstudio.CodeOSS.desktop`)
Crie `~/.local/share/applications/com.visualstudio.CodeOSS.desktop` para que o GNOME Dash e o gerenciador de janelas do Wayland associem a janela do VSCodium diretamente ao **Codium 2** e ao seu ícone verde:

```ini
[Desktop Entry]
Name=Codium 2
Comment=VSCodium with Antigravity Account Switcher Proxy
GenericName=Text Editor
Exec=/home/<user>/.local/bin/codium2 %F
Icon=/home/<user>/.local/share/icons/codium2.png
Type=Application
StartupNotify=true
StartupWMClass=VSCodium
Categories=TextEditor;Development;IDE;
MimeType=text/plain;inode/directory;application/x-codium-workspace;
Actions=new-empty-window;
Keywords=vscodium;codium;codium2;antigravity;vscode;

[Desktop Action new-empty-window]
Name=New Empty Window
Exec=/home/<user>/.local/bin/codium2 --new-window %F
Icon=/home/<user>/.local/share/icons/codium2.png
```
Execute `update-desktop-database ~/.local/share/applications/` para registrar.

---

## Headless / Remote Control (`systemd`) e Host Compartilhado

Para executar o `antigravity-account-switcher` de forma persistente no boot junto com o `agy remote-control`:

### 1. Serviço de Usuário `systemd` (`antigravity-switcher.service`)
Crie `~/.config/systemd/user/antigravity-switcher.service` (habilite `loginctl enable-linger "$USER"` para iniciar no boot sem login):

```ini
[Unit]
Description=Antigravity Account Switcher proxy daemon
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
Type=simple
ExecStart=%h/.local/bin/antigravity-account-switcher serve --bind 127.0.0.1 --port 1831
ExecStartPost=/bin/sh -c 'for _ in $(seq 1 30); do curl -sf -m 1 http://127.0.0.1:1831/api/status >/dev/null && exit 0; sleep 0.2; done; exit 1'
Restart=on-failure
RestartSec=5s
TimeoutStopSec=15s

[Install]
WantedBy=default.target
```

Depois habilite:
```bash
systemctl --user daemon-reload
systemctl --user enable --now antigravity-switcher.service
```

### 2. Conectar `agy remote-control` via Drop-In
No Linux desktop, `agy remote-control start` exige um token em arquivo (o GNOME Keyring não é usado pelo daemon de boot). Execute `agy login` uma vez se solicitado, depois registre o daemon e adicione um drop-in que sobrevive a futuras execuções de `agy remote-control start`:

```bash
agy remote-control start --name <instance-name>
mkdir -p ~/.config/systemd/user/antigravity-cli-daemon.service.d
cat <<'EOF' > ~/.config/systemd/user/antigravity-cli-daemon.service.d/switcher.conf
[Unit]
Wants=antigravity-switcher.service
After=antigravity-switcher.service

[Service]
Environment="CLOUD_CODE_URL=http://127.0.0.1:1831"
EOF
systemctl --user daemon-reload
systemctl --user restart antigravity-cli-daemon.service
```

> [!TIP]
> Em servidores headless, adicione contas com `antigravity-account-switcher add-account --no-browser`.

### 3. Compartilhar um Host Sempre Ligado via Túnel SSH Restrito
Mantenha o switcher vinculado estritamente a `127.0.0.1:1831` — **não** o exponha diretamente em um IP da LAN: o painel/API não possui autenticação e `isAllowedMutationOrigin` rejeita mutações cujo `Origin` não seja `127.0.0.1`, `localhost` ou `::1` (`403`).

Para compartilhar um único switcher sempre ligado entre várias máquinas (com um único poller de cotas e estado 429 compartilhado):
1. No **servidor**, autorize uma chave ED25519 dedicada em `authorized_keys` restrita apenas a port-forwarding:
   ```text
   restrict,port-forwarding,permitopen="127.0.0.1:1831",command="/bin/false" ssh-ed25519 <PUBKEY> switcher-tunnel@<client>
   ```
2. No **cliente**, execute uma unidade de túnel `systemd` (`antigravity-switcher-tunnel.service`) encaminhando `127.0.0.1:1831` para o servidor:
   ```ini
   ExecStart=/usr/bin/ssh -N -T -i %h/.ssh/id_ed25519_tunnel -o IdentitiesOnly=yes -o BatchMode=yes -o ExitOnForwardFailure=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=3 -L 127.0.0.1:1831:127.0.0.1:1831 <user>@<server-ip>
   Restart=always
   RestartSec=5s
   ```
3. Aponte wrappers do cliente (`agy2`, `codium2`) e `antigravity-cli-daemon.service.d/switcher.conf` para `antigravity-switcher-tunnel.service` (`Wants=`/`After=`) e `CLOUD_CODE_URL=http://127.0.0.1:1831`, sem iniciar um daemon `serve` local (evitando split-brain).

---

## Referência de Comandos da CLI

A CLI disponibiliza comandos para supervisão, troca manual e configuração:

| Comando | Descrição |
| :--- | :--- |
| `launch` | **(Recomendado)** Inicia o Antigravity 2.0 sob a supervisão do proxy acoplado. |
| `serve` | Inicia o proxy local, monitor de cotas em segundo plano e dashboard web como serviço. |
| `stop` | Encerra graciosamente um daemon do switcher em execução em segundo plano. |
| `wrap -- <comando>` | Executa qualquer comando arbitrário injetando o proxy apenas naquele processo. |
| `add-account` | Inicia o fluxo OAuth2 loopback (RFC 8252) no navegador para cadastrar uma nova conta Google. |
| `list-accounts` | Exibe todas as contas cadastradas, qual está ativa e as porcentagens de cota. |
| `refresh-quotas` | Força a sincronização imediata de cotas com o Google para todas as contas. |
| `status` | Mostra a conta ativa no momento, métricas de tokens e saúde do switcher. |
| `config` | Consulta ou atualiza configurações persistentes (`get`, `set`, `list`). |
| `install-desktop` | Cria o atalho `.desktop` no menu do GNOME/XDG com o ícone oficial. |
| `uninstall-desktop`| Remove o atalho `.desktop` do menu do sistema. |
| `version` | Exibe a versão compilada, hash do commit e data de build. |

### Flags Úteis

- **Abrir o Dashboard Web no Navegador ao Iniciar:**
  ```bash
  antigravity-account-switcher launch --open
  ```
- **Adicionar Conta em Servidor Remoto / Sem Navegador (SSH / Headless):**
  ```bash
  antigravity-account-switcher add-account --no-browser
  ```
- **Especificar Porta Customizada:**
  ```bash
  antigravity-account-switcher launch --port 1831
  ```
- **Limite Customizado do Buffer de Requisições (MB):**
  ```bash
  antigravity-account-switcher launch --max-body-mb 150
  ```
  *(Pré-aloca capacidade em memória para replays rápidos; também disponível em `serve` e `wrap`)*
- **Fallback Multi-Modelo no Momento da Execução:**
  ```bash
  antigravity-account-switcher launch --fallback-secondary --model-primary gemini-2.5-pro --model-secondary claude-3-7-sonnet
  ```
- **Modo Privacidade no Dashboard Web:**
  Clique no botão **Privacidade** no cabeçalho do painel ou pressione <kbd>P</kbd> para borrar visualmente e ofuscar todos os e-mails das contas Google (cards de contas, rota ativa e logs de eventos em tempo real), permitindo capturas de tela e transmissões sem vazamento de dados pessoais.

---

## Fallback Multi-Modelo & Auto-Recuperação

O switcher conta com um sistema inteligente de contingência multi-modelo para evitar interrupções no fluxo de desenvolvimento:

### 1. Fallback Intra-Conta de Modelos
Quando a cota do modelo principal se esgota (ex.: `gemini-2.5-pro` ou `claude-3-7-sonnet`), o switcher pode recorrer automaticamente a um modelo secundário mais leve (como `gemini-2.5-flash` ou `claude-3-5-sonnet`) na **mesma conta** antes de alternar para a próxima conta do pool.
- Suporta tanto fallback **entre famílias** (`claude-3-7-sonnet` -> `gemini-2.5-flash`) quanto **dentro da mesma família** (`gemini-2.5-pro` -> `gemini-2.5-flash`, que possuem limites de cota independentes no Google Cloud Code PA).
- Conta com **otimização preditiva**: se a telemetria indicar 0% de cota restante no modelo primário, as requisições são redirecionadas proativamente sem a penalidade de latência de esperar por um erro HTTP 429.
- Assim que o monitor em segundo plano detecta a restauração da cota primária, as requisições voltam automaticamente ao modelo principal configurado.

### 2. Configuração pelo Dashboard Web
Você pode gerenciar as preferências de modelos diretamente pelo navegador (`http://127.0.0.1:8080` ou `launch --open`):
- **Fallback Unificado por Linha**: Clique em **↪** em qualquer linha de modelo para abrir o popover de fallback ancorado. Configure os modelos Primário e Secundário com ordem de failover configurável: **Pool-first** (rotaciona todas as contas disponíveis no modelo primário antes de degradar qualidade) ou **Same-account first** (degrada o modelo na conta ativa antes de alternar). Os modelos são agrupados por disponibilidade de conta (`Nesta Conta` vs `Outras Contas no Pool`).
- **Descoberta de Modelos**: Clique no botão de atualização no cabeçalho para consultar os endpoints do `language_server` / Cloud Code PA. Endpoints internos (`tab_*`, `chat_*`) são filtrados da interface automaticamente.
- **Suporte de Modelos por Conta**: Cada cartão exibe de forma limpa os modelos descobertos e suportados pelo plano daquela conta, com pills de esforço de raciocínio e botões **↪** para configuração de fallback.
- **Fixação por Categoria & Roteamento por Bordas de Bucket**: Fixe contas separadamente para Claude/GPT ou Gemini (`POST /api/accounts/{id}/select` com `{"category": "..."}`). Cada grupo de modelos conta com bordas visuais diretas e controles integrados indicando o estado de roteamento: `🔄 Pool` (failover automático) vs `🔒 Solo` (bloqueia rotação na conta, devolvendo 429 para proteger as outras contas). Contas também podem desativar categorias inteiras (`🚫 Off / Excluído`) com um clique (`PUT /api/accounts/{id}/categories`).
- **Linhas de Modelos Consolidadas**: Variantes de esforço de raciocínio (`High`, `Med`, `Low`, `Think`) são unificadas em linhas únicas por modelo base, exibidas como pills compactas de capacidade.
- **Badges de Roteamento Exclusivo**: Modelos fornecidos exclusivamente por uma única conta no pool exibem uma badge `[Pool Route ⚡]` com dicas de contexto. A seleção de um modelo exclusivo na IDE encaminha diretamente para sua conta provedora, mesmo que a conta ou categoria esteja em `STANDBY`.
- **Recarregamento Sem Reiniciar**: Salvar as configurações atualiza o `config.json` e o motor de proxy aplica as mudanças imediatamente sem necessidade de reiniciar o Antigravity 2.0 ou o daemon.

### 3. Recuperação Automática de Assinatura de Pensamento (HTTP 400)
Ao alternar entre provedores de modelos (ex.: Claude <-> Gemini) ou em sessões de múltiplos turnos, o Google Cloud Code PA valida blocos criptográficos HMAC de raciocínio (`thought_signature` ou blocos de `thinking` do Claude). Assinaturas incompatíveis ou corrompidas causam erro `HTTP 400 ("Corrupted thought signature" ou "Invalid signature in thinking block")`.

**O switcher recupera esse erro automaticamente em tempo real:**
- O proxy intercepta a resposta HTTP 400 antes que ela chegue ao cliente.
- Aplica sanitização transparente no payload (injetando `skip_thought_signature_validator` ou limpando blocos de HMAC incompatíveis) preservando todo o histórico de conversação do usuário.
- Reenvia a requisição imediatamente em memória para o Google Cloud Code PA, garantindo que o agente continue pensando sem travar o editor ou interromper a sessão de código.

### 4. Lista Unificada de Modelos do Pool
O `language_server` consulta o proxy para montar o seletor de modelos (`POST /v1internal:fetchAvailableModels`). Como essa requisição não informa modelo, um proxy ingênuo responderia apenas com os modelos da conta ativa, ocultando modelos que outra conta do pool pode atender.

**O switcher responde com a união de todo o pool:**
- A requisição é distribuída simultaneamente para todas as contas habilitadas (concorrência limitada, timeout de 5s por conta), cada uma com seu próprio token Bearer.
- As respostas são mescladas em um único catálogo: união do mapa `models`, ordenação `agentModelSorts` combinada e `defaultAgentModelId` da conta ativa. Campos desconhecidos do upstream são preservados exatamente como vieram.
- **Paridade com Antigravity IDE**: Modelos adicionais do pool são integrados diretamente em `groups[0].modelIds`, garantindo visibilidade total no seletor do editor, que renderiza estritamente o grupo primário.
- **Roteamento de Resumo de Cota**: Requisições de cota sem modelo (`POST /v1internal:retrieveUserQuotaSummary`) são encaminhadas para a conta do assistente principal (`claude_gpt`), mantendo o painel de uso do IDE com os limites reais da conta ativa.
- O catálogo mesclado é mantido em cache por 60 segundos e invalidado assim que a composição do pool muda.
- Cada mesclagem também atualiza `account_model_rules`, para que o roteamento por elegibilidade saiba imediatamente qual conta pode atender cada modelo.

Contas esgotadas continuam contribuindo com seus modelos: falta de cota é temporária, portanto o modelo permanece visível no seletor e é roteado para uma conta com cota disponível quando selecionado.

### 5. Referência da API REST

O servidor web embutido expõe endpoints locais de gerenciamento JSON e SSE (`http://127.0.0.1:8080`):

| Endpoint | Método | Descrição |
| :--- | :--- | :--- |
| `/api/accounts` | `GET` | Lista todas as contas cadastradas, baldes de cota e ponteiros de roteamento ativo. |
| `/api/accounts/{id}/select` | `POST` | Fixa uma conta globalmente ou para uma categoria específica (`claude_gpt`, `gemini`). |
| `/api/accounts/{id}/categories` | `PUT` | Atualiza exclusões de categorias (`disabled_categories`). |
| `/api/accounts/{id}/models` | `PUT` | Atualiza regras de ativação por modelo na conta. |
| `/api/accounts/{id}/models/select` | `POST` | Fixa ou remove prioridade de roteamento por modelo (`model_ids`, `active`) na conta. |
| `/api/quota/refresh` | `POST` | Dispara atualização forçada e imediata de cota junto ao Google para todas as contas (timeout de 10s). |
| `/api/metrics` | `GET` | Métricas de tokens e agregados diários; suporta histórico localizado via `?tz=America/Sao_Paulo` ou `?tz_offset=-180`. |
| `/api/conversations` | `GET` | Uso agregado de tokens por conversa, último modelo e modo de raciocínio (`?limit=50`). |
| `/api/events` | `GET` | Transmissão SSE em tempo real de roteamento, failover, badges de raciocínio e chips de conversa clicáveis para filtrar (trechos iniciais ofuscados no Modo Privacidade). |

---

## Referência de Configuração

As configurações ficam salvas em formato JSON em `~/.config/antigravity-account-switcher/config.json`.

```bash
# Ver todas as configurações atuais
antigravity-account-switcher config list

# Definir caminho do executável do Antigravity 2.0
antigravity-account-switcher config set antigravity_bin ~/.local/share/antigravity/antigravity

# Definir porta padrão do dashboard web
antigravity-account-switcher config set port 1831

# Ajustar intervalo de checagem de cotas em segundo plano
antigravity-account-switcher config set quota_interval 60s

# Configurar modelos primário e secundário de contingência
antigravity-account-switcher config set model_primary gemini-2.5-pro
antigravity-account-switcher config set model_secondary claude-3-7-sonnet

# Habilitar o fallback intra-conta antes de alternar de conta
antigravity-account-switcher config set fallback_secondary_enabled true
```

### Variáveis de Ambiente

| Variável | Descrição |
| :--- | :--- |
| `ANTIGRAVITY_BIN` | Caminho explícito para o executável do Antigravity 2.0. |
| `ANTIGRAVITY_PORT` | Sobrescreve a porta do proxy e dashboard. |
| `ANTIGRAVITY_DB_PATH` | Caminho para o banco de dados SQLite (padrão: `~/.config/.../accounts.db`). |
| `ANTIGRAVITY_CLIENT_ID` | Sobrescrita opcional do Client ID do Google Cloud Console. |
| `ANTIGRAVITY_CLIENT_SECRET` | Sobrescrita opcional do Client Secret do Google Cloud Console. |
| `ANTIGRAVITY_MODEL_PRIMARY` | Sobrescreve o modelo primário configurado. |
| `ANTIGRAVITY_MODEL_SECONDARY` | Sobrescreve o modelo secundário de contingência. |
| `ANTIGRAVITY_FALLBACK_SECONDARY_ENABLED` | Habilita/desabilita o fallback intra-conta (`true`/`false`). |
| `ANTIGRAVITY_FALLBACK_STRATEGY` | Estratégia de failover: `pool_first` (padrão) ou `account_first`. |
| `ANTIGRAVITY_MAX_BODY_MB` | Tamanho máximo do buffer de corpo da requisição em MB (padrão: `100`). |

---

## Arquitetura

```text
               +-----------------------------------+
               |          Antigravity 2.0          |
               |    (Processo Filho via Supervisor)|
               +-----------------+-----------------+
                                 | CLOUD_CODE_URL (failover; CONNECT pass-through em launch/wrap)
                                 v
+------------------------------------------------------------------+
|              ANTIGRAVITY ACCOUNT SWITCHER (Binário Único)        |
|                                                                  |
|   +--------------------+     +-------------------------------+   |
|   |   Dashboard Web    |     |     Proxy Reverso em Processo |   |
|   |  (HTML5/Tailwind)  |     | * Bearer Token Dinâmico       |   |
|   |  http://127.0.0.1  |     | * Buffer de Replay de 100MB   |   |
|   +---------+----------+     | * Túnel RFC 7231 CONNECT      |   |
|             |                +---------------+---------------+   |
|             v                                |                   |
|   +--------------------+         HTTP 429    | Tokens SSE        |
|   | Banco SQLite WAL   |<--------------------+                   |
|   | * accounts.db      |                     v                   |
|   | * métricas tokens  |     +-------------------------------+   |
|   +---------+----------+     | Daemon de Monitor de Cotas    |   |
|             ^                | * Auto-restaura após o reset  |   |
|             +----------------+ * User-Agent oficial Google PA|   |
+----------------------------------------------+-------------------+
                                               |
                                               v
                              +--------------------------------+
                              | Infraestrutura Google CloudCode|
                              +--------------------------------+
```

---

## Solução de Problemas & Perguntas Frequentes (FAQ)

#### 1. "Could not automatically locate Antigravity binary"
Se a sua instalação do Antigravity 2.0 estiver em um diretório personalizado que não foi detectado automaticamente, aponte para o executável:
```bash
antigravity-account-switcher config set antigravity_bin /caminho/para/antigravity
```

#### 2. Isso interfere na digitação por voz (Speech-to-Text) do Antigravity?
Não. Wrappers usando apenas `CLOUD_CODE_URL` não interceptam `speech.googleapis.com`, e `launch`/`wrap` definem automaticamente `NO_PROXY=speech.googleapis.com` com tunelamento TCP bruto via RFC 7231 em conexões `CONNECT`, garantindo latência zero e funcionamento perfeito do áudio.

#### 3. Onde ficam guardados meus tokens e credenciais?
Os tokens ficam armazenados exclusivamente no seu disco local, no banco SQLite protegido em `~/.config/antigravity-account-switcher/accounts.db`. Nenhuma informação, token ou métrica jamais sai da sua máquina.

#### 4. Como faço para desinstalar completamente e apagar todos os dados?
```bash
# 1. Remove o atalho do menu desktop
antigravity-account-switcher uninstall-desktop

# 2. Remove o binário
make uninstall

# 3. Exclui a pasta de configurações e o banco de dados
rm -rf ~/.config/antigravity-account-switcher
```

#### 5. A autoatualização nativa ("Check for Updates") funciona?
Sim! No Linux, o Antigravity 2.0 utiliza o mecanismo `AppImageUpdater` do Electron. Ao rodar o Antigravity a partir do arquivo `.tar.gz` descompactado sem um runtime de AppImage, a opção `Help -> Check for Updates` costuma falhar com `ERR_UPDATER_OLD_FILE_NOT_FOUND` pela ausência da variável de ambiente `APPIMAGE`.

**O Antigravity Account Switcher corrige isso de fábrica.** Ao iniciar via `antigravity-account-switcher launch` (ou pelo atalho desktop criado por `install-desktop`), o supervisor injeta automaticamente a variável `APPIMAGE` apontando para o binário correto no processo do Antigravity 2.0, permitindo que a verificação de atualizações e a atualização automática funcionem perfeitamente.

#### 6. Erro "Verification Required" no Antigravity / `agy`
O Google Cloud Code PA ocasionalmente retorna HTTP `403 PERMISSION_DENIED` (`VALIDATION_REQUIRED`) com uma `validation_url` temporária de verificação para uma conta específica do pool. Ao usar prioridade por modelo ou roteamento por categoria, a conta que precisa de verificação pode ser diferente da conta conectada no `agy`.

**Como o switcher lida com isso:**
- Faz o parse automático de payloads `VALIDATION_REQUIRED` (objetos HTTP 403, arrays de erro de streaming e chunks de erro SSE) preservando a resposta original intacta.
- Registra um evento **`VERIFY REQUIRED`** no **Live Proxy Event Stream** com o e-mail exato da conta, o modelo e o link clicável de verificação (com os metadados completos no drawer expansível).
- Exibe um banner de alerta **Verification Required** no topo do Dashboard Web com os botões **`Verify Account ↗`** e **`Copy URL`**.
- Abra o link (ou cole-o usando **`Copy URL`**) em um perfil de navegador conectado àquela conta Google específica para concluir a verificação. Assim que uma requisição for concluída com sucesso nessa conta, o alerta desaparece automaticamente.

---

## Valor do Plano & Comparação com Concorrentes

O painel web inclui a seção **Plan Value & Competitor Comparison** para comparar suas contas Google AI Pro / AI Ultra com planos da Anthropic (Claude Pro / Max) e OpenAI (ChatGPT Plus / Codex) em uma escala padronizada de valor equivalente de API (USD):

- **Valoração Equivalente de API**: Tokens de streaming SSE e respostas unárias `usageMetadata` (entrada sem cache, leitura de cache, escrita de cache, tool-use, saída e thoughts sem dupla contagem) são convertidos com base nos preços oficiais por 1M de tokens (`GET/PUT/DELETE /api/analytics/pricing`), incluindo o desconto implícito de 95% de cache e preço plano de 1M no Gemini 4 e o desconto de 90% com faixa `>200k` do Gemini 2.5/3 Pro.
- **Calibração por Queima de Cota**: A tabela append-only `quota_snapshots` registra quedas monotônicas de `remaining_fraction` em fluxos unificados `(account, category, window)` (com âncoras pré-janela e consultas reais no upstream em 429) para estimar tetos implícitos ponderados de 5h e semanais por categoria (`claude_gpt` vs `gemini`) e multiplicadores de retorno (`×`).
- **Comparação por Conta & Exportação**: Compare variações entre contas do pool, edite baselines de concorrentes (`GET/PUT/DELETE /api/analytics/benchmarks`) e planos por conta (`PUT /api/accounts/{id}/plan`), e exporte relatórios em CSV ou JSON (`GET /api/analytics/export`).

---

## Segurança

Consulte [SECURITY.md](SECURITY.md) para detalhes sobre políticas de reporte de vulnerabilidades e conformidade com a especificação RFC 8252 §8.5 para clientes OAuth 2.0 públicos.

---

## Como Contribuir

Contribuições são muito bem-vindas! Consulte o arquivo [CONTRIBUTING.md](CONTRIBUTING.md) para instruções de ambiente de desenvolvimento, execução dos testes com detector de race e padrões de Pull Request.

---

## Licença

Distribuído sob a licença MIT © 2026 Muriel Gasparini. Veja [LICENSE](LICENSE) para mais detalhes.
