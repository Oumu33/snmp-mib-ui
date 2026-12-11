[简体中文](README.md) | [English](README.en.md) | [繁體中文](README.zh-TW.md) | [日本語](README.ja.md) | [한국어](README.ko.md) | [Español](README.es.md) | [Français](README.fr.md) | [Deutsch](README.de.md) | **Português** | [Русский](README.ru.md) | [العربية](README.ar.md) | [हिन्दी](README.hi.md) | [Bahasa Indonesia](README.id.md) | [Tiếng Việt](README.vi.md) | [ไทย](README.th.md)

# mibui-fusion — Plataforma de Monitoramento SNMP

**Uma plataforma de monitoramento SNMP com MIB/OID como cidadãos de primeira classe.**

Integração e coleta de dispositivos, implantação e entrega de configurações de componentes de monitoramento por dois canais (systemd / Docker), implantação em cluster, grafo de relacionamentos e síntese de integridade — da importação de uma MIB de fornecedor até ver gráficos no Grafana, sem escrever manualmente uma única linha de configuração de coleta. Todos os 29 componentes registrados são implantáveis (Topology Exporter e Redfish Exporter usam o canal systemd e estão registrados como pendentes de calibração em produção); topology e redfish-exporter rodam via systemd (artefatos oficiais registrados e verificados com implantações reais; não existe imagem Docker oficial, encerrado conforme a política).

[![GitHub stars](https://img.shields.io/github/stars/Oumu33/snmp-mib-ui?style=flat-square&logo=github)](https://github.com/Oumu33/snmp-mib-ui)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?style=flat-square&logo=go&logoColor=white)
![Components](https://img.shields.io/badge/Components-29-7c3aed?style=flat-square)
![Config engines](https://img.shields.io/badge/Config%20engines-3-059669?style=flat-square)

![Grafo de relacionamentos](docs/images/graph.png)

*Grafo de relacionamentos (a página principal): um grafo de componentes gerado automaticamente a partir de implantações, vínculos e estado de coleta reais. Quem coleta quem, quem escreve em qual armazenamento e quais vínculos são desconhecidos — visível de relance. O desconhecido nunca é pintado de verde.*

## Como funciona

![Arquitetura](docs/images/architecture.svg)

1. **Integrar e selecionar**: registre dispositivos e credenciais, importe MIBs de fornecedores. A seleção de OID usa por padrão a análise direta da MIB; o mapeamento semântico apenas aprimora, nunca bloqueia.
2. **Medir primeiro, depois gerar**: o assistente de configuração testa cada OID no dispositivo real; somente OIDs que retornam valores são selecionados. OIDs com falha são explicitamente mantidos ou descartados — se falharem no teste, nenhuma configuração é gerada a partir deles.
3. **Gerar configuração**: três motores geram snmp.yml e a configuração de scrape do vmagent em par, com base na seleção e nos vínculos. O destino de escrita é gravado na própria configuração, não escondido em flags de implantação.
4. **Mesclar, entregar, implantar**: as configurações são mescladas, nunca sobrescritas. Os 29 componentes registrados são implantados via systemd / Docker; o Agent no host apenas escreve arquivos, recarrega e relata por pedido.
5. **Gerar gráficos e sintetizar**: o construtor de painéis configura gráficos automaticamente por semântica e os entrega ao Grafana; a plataforma sonda continuamente componentes e fontes de dados e sintetiza a visão geral e o grafo de relacionamentos.

## Capturas de tela

### Visão geral da plataforma

![Visão geral da plataforma](docs/images/overview.png)

*Contadores globais, painéis de integridade e implantações/anomalias recentes em uma tela, tudo sintetizado a partir de sondagens ao vivo, com o carimbo de data/hora dos dados no topo.*

### Grafo de relacionamentos

![Grafo de relacionamentos](docs/images/graph.png)

*Camada de componentes / camada de topologia de dispositivos / camada de sobreposição; cada aresta corresponde a um vínculo ou relacionamento de coleta real.*

### Assistente de implantação

![Assistente de implantação](docs/images/deploy-wizard.png)

*Escolha componentes, versões, hosts e modo, depois confirme o arquivo de configuração no editor renderizado antes de fazer o pedido.*

### Assistente de geração de configuração

![Assistente de geração de configuração](docs/images/config-gen.png)

*Oito passos até a geração: resumo, resultados de validação e a prévia completa do snmp.yml em uma tela; a entrega vem depois que a versão é salva.*

### Implantação em cluster

![Implantação em cluster](docs/images/cluster.png)

*Escolha hosts, atribua papéis e faça o pedido em uma tela; o estado do grupo segue apenas a verificação ao vivo, e o rollback só é marcado após verificações reais de parada e esvaziamento.*

### Construtor de painéis

![Construtor de painéis](docs/images/panel-builder.png)

*Escolha uma fonte de dados e dispositivos, marque algumas métricas e obtenha gráficos reais (agregado / top 10 / lista / mural de status) na hora, depois entregue ao Grafana.*

> Política de redução da interface: a documentação de uso vive neste README; a interface mantém apenas as próprias operações, sem paredes de texto explicativo — as páginas retêm apenas rótulos de campos, títulos de passos e dicas ⓘ que abrem ao clicar.

## Implantação

### Opção 1: Docker (recomendado)

Um contêiner serve tanto a interface quanto a API na porta 3001; os dados vivem no volume nomeado `mibui-data`.

A imagem é publicada no Alibaba Cloud Container Registry (amigável para pulls a partir da China). Escolha o comando para a arquitetura da sua máquina e execute-o diretamente (sem necessidade de clonar o repositório):

**x86_64 (amd64, PC / servidor típico):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-amd64
```

**ARM64 (Raspberry Pi / servidor ARM / Apple Silicon):**

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped evans743/snmp-mib-ui:latest-arm64
```

Users in China can use the Alibaba Cloud mirror (`registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui`), x86_64 / ARM64:

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-amd64
```

```bash
docker run -d --name snmp-mib-ui -p 3001:3001 -v mibui-data:/app/data --restart unless-stopped registry.cn-hangzhou.aliyuncs.com/evans743/snmp-mib-ui:latest-arm64
```


Observação: `latest` / `v3.0.0` são manifestos multiarquitetura; o Docker também fará pull da arquitetura correta automaticamente. Tags versionadas por arquitetura funcionam da mesma forma: `v3.0.0-amd64`, `v3.0.0-arm64`.

Ou use compose (salve o seguinte como `docker-compose.yml`, depois `docker compose up -d`):

```yaml
services:
  snmp-mib-ui:
    image: evans743/snmp-mib-ui:latest
    container_name: snmp-mib-ui
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - mibui-data:/app/data
    environment:
      TZ: Asia/Shanghai
volumes:
  mibui-data:
```

Para compilar localmente: clone este repositório, comente a linha `image:` em `docker-compose.yml`, descomente `build: .`, depois `docker compose up -d --build`.

Abra `http://<host>:3001`. A primeira inicialização executa um assistente de dois passos: definir a chave mestra → criar a conta de administrador, depois fazer login. Os dados persistem no volume `mibui-data` (`/app/data` no contêiner, incluindo `platform.db`, a chave mestra `master.key`, backups e artefatos de implantação); reiniciar/atualizar o contêiner mantém os dados. `docker compose down` mantém o volume; apenas `docker compose down -v` o apaga.

Variáveis de ambiente opcionais (na seção `environment` de `docker-compose.yml`):

- `MIBUI_VERIFY_VM_BASE_URL`: URL base do VictoriaMetrics (fonte de evidências para vereditos de implantação), padrão `http://127.0.0.1:8428`; se o VM rodar no host, use `http://host.docker.internal:8428`.
- `TZ`: fuso horário; padrão é a configuração da imagem, `Asia/Shanghai` no exemplo compose.

Para alterar a porta, edite o lado esquerdo de `ports` em `docker-compose.yml` (ex.: `"8080:3001"`).

### Opção 2: Compilar a partir do código-fonte

Requer Go 1.26 e Node 22.

```bash
cd frontend && npm ci && npm run build && cd ..
cd backend && go build -o server ./cmd/server && cd ..
mkdir -p run && cp backend/server run/ && cp -r backend/migrations backend/seed run/
mkdir -p run/configs && cp deploy/server.docker.yaml run/configs/server.yaml
cp -r frontend/dist run/web
cd run && MIBUI_WEB_ROOT=$PWD/web ./server
```

Abra `http://<host>:3001` e complete os mesmos dois passos da primeira inicialização. Os dados vivem em `data/` sob o diretório de execução (`platform.db`, chave mestra, backups, artefatos) — faça backup de todo o diretório. Endereço de escuta, caminhos de dados etc. são definidos em `configs/server.yaml`.

## Documentação de funcionalidades

<details>
<summary><b>Documentação de funcionalidades (clique para expandir todas as seções)</b></summary>

### Sumário

- [Grafo de relacionamentos (/)](#sec-graph)
- [Assistente de implantação (/deploy-wizard)](#sec-deploy-wizard)
- [Vínculo de componentes com um clique (passo de configuração do assistente de implantação)](#sec-links)
- [Gerenciamento de configurações (/config-management)](#sec-config-management)
- [Assistente de geração de configuração (/config) — três motores, oito passos](#sec-config-gen)
- [Visão geral da plataforma (/overview)](#sec-overview)
- [Centro de implantação (/deploy-center)](#sec-deploy-center)
- [Implantação em cluster (/cluster-deploy)](#sec-cluster)
- [Implantação em grupo do Nightingale (chave do componente: nightingale)](#sec-nightingale)
- [Hosts e detalhe do host (/hosts)](#sec-hosts)
- [Dispositivos (/devices)](#sec-devices)
- [Registro de componentes e versões (passo 2 do assistente de implantação)](#sec-components)
- [Prometheus (chave do componente: prometheus)](#sec-prometheus)
- [Categraf (chave do componente: categraf)](#sec-categraf)
- [Pacote de painéis de componentes da plataforma Grafana (entregue automaticamente com o grafana)](#sec-grafana-pack)
- [Credenciais (/credentials)](#sec-credentials)
- [Biblioteca MIB e árvore OID (/mib-library, /mib-oid)](#sec-mib)
- [Ativos de modelo (aposentado)](#sec-templates)
- [Qualidade de coleta (/quality)](#sec-quality)
- [Logs (/logs)](#sec-logs)
- [Centro de eventos (/events)](#sec-events)
- [Auditoria (/audit)](#sec-audit)
- [Centro de tarefas e detalhe da tarefa (/tasks)](#sec-tasks)
- [Primeira inicialização (/setup)](#sec-setup)
- [Configurações (/settings)](#sec-settings)
- [Backup e restauração (página de configurações)](#sec-backup)
- [Ferramenta de preenchimento de digest de versão (comando de operações)](#sec-version-tool)
- [Fontes de dados (página "Fontes de dados" do grupo Ops)](#sec-datasources)
- [Construtor de painéis (página "Construtor de painéis" do grupo Ops)](#sec-panel-builder)
- [Quatro cores de status](#sec-states)

Cada seção fica recolhida por padrão; clique para lê-la por completo.

<a id="sec-graph"></a>
<details>
<summary><b>Grafo de relacionamentos (/)</b></summary>



- Clique em um nó / aresta / grupo de hosts para detalhes; cinza = estado desconhecido, e o desconhecido nunca é pintado de verde.
- As arestas vêm de registros reais: relacionamentos de implantação de instâncias e vínculos armazenados pelo "vínculo de componentes com um clique" formam o grafo automaticamente. Quando um par é desinstalado ou seu endereço muda, a aresta e o vínculo são marcados como obsoletos (stale) com um motivo, nunca mantidos silenciosamente.

</details>

<a id="sec-deploy-wizard"></a>
<details>
<summary><b>Assistente de implantação (/deploy-wizard)</b></summary>



- Seis passos: escolher componentes → escolher versões → escolher hosts → modo de implantação → arquivos de configuração → prévia e pedido. A execução da implantação está aberta.
- O passo de versão usa o VersionPicker de toda a plataforma: selecione em um menu suspenso, sem digitar números de versão manualmente. As opções são versões bloqueadas com evidências no registro de versões (versão + fonte oficial + sha256, alinhadas ao livro-razão de preparação); conjuntos vazios são mostrados como estão.
- O passo de configuração mostra a saída completa do configgen, editável pelo canal de rascunho da plataforma com validação; é a mesma linha config_versions fixada pelo pedido — o frontend nunca monta sua própria cópia.
- A chave de idempotência do pedido é o hash do plano; dry_run é uma pré-verificação real, execute é execução real.
- Modo modelo (caixa de seleção no passo de host): não escolha nenhum host e gere uma configuração "versão modelo, não vinculada a nenhum host" a partir dos padrões da plataforma, para pré-visualizar/editar o modelo primeiro. Versões modelo não podem ser entregues diretamente; ativá-lo limpa os hosts marcados, e marcar qualquer host sai do modo modelo.
- Registro de artefatos de execução: componentes systemd devem registrar artefatos locais um a um (os caminhos devem estar dentro do diretório de artefatos da plataforma); para componentes em modo docker, a imagem é o artefato (verificada contra o digest bloqueado), sem necessidade de registro.
- Pedidos dry_run não escrevem nada em disco (o passo de configuração mostra skipped explicitamente); a reconciliação de hash em disco aparece no recibo do pedido execute.
- Passo de componentes: marcar um componente inclui automaticamente todas as dependências; recusar dependências estando sem elas é bloqueado pela API de prévia.
- Passo de hosts: apenas hosts integrados são selecionáveis; hosts não integrados/aposentados são bloqueados.
- Passo de modo: por componente, escolha systemd ou docker; modos diferentes significam planos diferentes. Imagens Docker são implantadas via compose contra o digest bloqueado. "Detectar Docker" sonda ao vivo e grava de volta no registro do host, e as pré-verificações de implantação sondam novamente.
- Passo de prévia/pedido: pedidos de instalação carregam a versão fixada no passo de configuração — componentes não modificados usam o original gerado, os modificados usam o rascunho validado.
- O passo de componentes é uma grade de blocos: todos os componentes em uma tela (apenas nomes), clique em um bloco para alternar; componentes não registrados aparecem como blocos desabilitados.
- Aceleração de pull de imagem (duas camadas): ① prefixo de imagem (Configurações "Aceleração de pull de imagem", apenas administradores): o registro oficial é sempre o padrão e a fonte da verdade; você pode definir um prefixo de registro espelho, ou deixá-lo vazio para pulls oficiais diretos. Com um prefixo, os pulls tentam o prefixo primeiro e ainda verificam contra o digest bloqueado (divergência = rejeitar); se o prefixo falhar ou o digest divergir, volta automaticamente à fonte oficial. A plataforma não traz endereços de espelhos públicos embutidos. ② pré-aquecimento do pedido: após a criação de um pedido de implantação execute, a plataforma faz pré-pull das imagens necessárias, pelo digest bloqueado, para cada host de destino, de modo que o passo formal de implantação acerte localmente. Os resultados do pré-aquecimento são registrados nos eventos de tarefa do pedido; falha no pré-aquecimento não bloqueia o pedido (o passo formal faz pull novamente por conta própria); pedidos de pré-verificação dry_run não pré-aquecem.

</details>

<a id="sec-links"></a>
<details>
<summary><b>Vínculo de componentes com um clique (passo de configuração do assistente de implantação)</b></summary>


- Campos que precisam de um endereço de par na configuração (o tipo "próximo salto" no painel direito do assistente) não precisam mais ser preenchidos manualmente: sob o campo, "Vincular componente implantado" lista pares já implantados na plataforma (componente @ host + o endereço completo que será gravado). Marque um e clique em "Salvar vínculo e reescrever configuração"; a plataforma monta o endereço a partir do host e da porta registrada do par e reescreve a configuração por completo. Depois salve o rascunho, valide e faça o pedido como de costume — sem tocar no arquivo de configuração.
- Apenas pares em estado de execução são selecionáveis; pares com estado anormal ou endpoints ausentes (host sem IP de gerenciamento, componente sem porta registrada) ficam acinzentados com motivos. Campos de seleção múltipla: remote write do vmagent (vários pares, várias flags), storageNode do vminsert/vmselect (unidos por vírgula); os demais são de seleção única.
- Pares vinculados são listados sob o campo e podem ser desvinculados um a um: após desvincular, a configuração é reescrita a partir dos pares restantes; desvincular todos restaura o valor anterior ao vínculo.
- Os vínculos são armazenados e entram automaticamente no grafo de relacionamentos (arestas de vínculo). Quando um par muda de host/porta ou é desinstalado, o vínculo antigo é sinalizado como "endereço alterado / par ausente" em vez de apontar silenciosamente para o endereço antigo — marque novamente e salve para atualizar a configuração para o endereço atual.
- O vínculo é por host único: com vários hosts selecionados no assistente, implante por host primeiro, depois vincule em um assistente de host único.
- Campos vinculáveis atualmente: remote_write do vmagent/alloy (pares vmauth, victoria-metrics, vminsert), saída do telegraf (victoria-metrics, vmauth), push do promtail (loki, victoria-logs), storageNode do vminsert/vmselect (vmstorage).
- O remote write do vmagent é a exceção (vínculo do tipo flag): o vmagent só respeita flags de inicialização e seu analisador de configuração de scrape rejeita explicitamente uma seção remote_write — o vínculo é apenas armazenado, o arquivo de configuração não é tocado, e na implantação docker a plataforma gera flags -remoteWrite.url a partir dos vínculos nos argumentos do contêiner; após alterar vínculos, reimplante o vmagent para aplicar. O estado do vínculo alimenta o hash do plano, de modo que refazer o pedido após uma alteração de vínculo não é engolido pela repetição idempotente. No canal systemd, as flags do vmagent vivem no arquivo unit; isso virá quando a geração de unit acompanhar.
- No canal docker, o -storageNode do vminsert/vmselect é igualmente renderizado pela plataforma no momento da implantação: o valor vinculado se existir um vínculo storageNode, caso contrário o endereço acessível do host do par (<IP de gerenciamento do host>:8400/8401) — não mais o 127.0.0.1 inacessível dentro do contêiner.

</details>

<a id="sec-config-management"></a>
<details>
<summary><b>Gerenciamento de configurações (/config-management)</b></summary>


- Entrada independente (grupo Ops): configurações de todos os componentes implantados são integradas automaticamente, com um inventário completo na primeira tela (host/componente/versão atual/estado de desvio/integridade); instâncias existentes podem ser integradas com um clique. Desvio "desconhecido" significa nunca entregue ou não integrado (sem versão ativa para comparar). Os "alvos de vínculo" na linha são os arquivos transportadores nos quais a versão real está montada (clique para gerenciar; um transportador pode conter várias versões).
- Ações na linha: ver histórico de versões, entregar uma versão escolhida, disparar reconciliação de desvio, adotar-e-confirmar (quando o estado do host difere da plataforma, veja o diff primeiro, depois decida adotá-lo como versão da plataforma ou sobrescrever por entrega). A reconciliação de desvio apenas compara hashes de arquivos do host com a versão ativa e marca — nunca sobrescreve. A adoção traz o arquivo atual do host de volta como rascunho da plataforma que se torna a versão ativa na confirmação (bom para o primeiro alinhamento após a integração).
- Cinco verificações rodam automaticamente antes da entrega: hash de conteúdo corresponde ao objeto validado, versão ativa não alterada por outra pessoa, confirmar diferenças quando a linha de base não é a versão ativa atual, confirmar em dobro alterações de remoção de módulo/classe de autenticação, e o método de aplicação do componente está verificado. Qualquer falha bloqueia com motivos listados.
- Após o canal de implantação terminar, o estado de integração é gravado de volta automaticamente — sem registro manual.

</details>

<a id="sec-config-gen"></a>
<details>
<summary><b>Assistente de geração de configuração (/config) — três motores, oito passos</b></summary>



Os três motores de coleta (SNMP, Telegraf, Categraf) compartilham um assistente de oito passos com passos e regras idênticos; apenas o formato da seção de escrita no passo 6 difere:

1. **Escolher motor e versões de componentes**: escolha o motor (snmp / telegraf / categraf), depois o componente coletor e a versão (menu suspenso de versões = versões bloqueadas no registro). Com o motor snmp, o vmagent é marcado automaticamente e bloqueado como acompanhante obrigatório (o snmp_exporter apenas traduz, o vmagent faz o scrape) e não pode ser desmarcado.
2. **Escolher dispositivos de destino**: seleção múltipla de dispositivos integrados; dispositivos sem pré-requisitos de geração ficam acinzentados com motivos (sem credenciais, sem instância coletora proprietária etc.) para que dispositivos com falha nunca entrem na geração.
3. **Escolher módulos MIB**: módulos aplicáveis são listados a partir da união das categorias dos dispositivos selecionados (aplicabilidade = registro semântico × conjunto padrão por tipo de dispositivo; lldp_neighbor é um especial de topologia, opt-in; o módulo ups aplica-se apenas a device_type=ups; módulos de nível de ativo ficam fora do conjunto de polling, mas o snmp.yml ainda os contém por completo).
4. **Selecionar OIDs / colunas de tabela**: o catálogo MIB é uma projeção do registro semântico; módulos fora da tabela falham fechados. Tabelas são selecionadas por coluna, e ifName está sempre incluído. A seleção rápida de categoria de OID fica no topo (tráfego de interface / erros e descartes / status de interface / CPU / sensores de integridade / sistema / ativos / LLDP / UPS, alinhada às famílias semânticas); clicar em uma categoria seleciona/desseleciona toda a família, sincronizado nos dois sentidos com a seleção por item.
5. **Verificação ao vivo por item**: cada item selecionado é realmente coletado (GET escalar, walk de coluna de tabela limitado a 20 linhas); apenas itens com valores passam, itens com falha são descartados por padrão (ou mantidos explicitamente, marcados user_kept_after_failed_test); todo o teste é registrado em auditoria. Condições de geração: cada dispositivo×módulo tem pelo menos 1 OID aprovado-ou-mantido e um conjunto de seleção salvo; seleções pendentes em outros módulos para um dispositivo escolhido bloqueiam todo esse dispositivo; quando as instâncias coletoras proprietárias diferem entre dispositivos, o primeiro dispositivo vence.
6. **Destino de escrita e vínculo**: "em qual backend de monitoramento escrever" é decidido aqui, não por flags de implantação: escolha o alvo de escrita na lista de fontes de dados (ou um par implantado via vínculo com um clique), e a plataforma renderiza a seção de escrita na saída — o motor snmp renderiza o remoteWrite e os alvos de scrape do vmagent, o telegraf renderiza [[outputs.*]], o categraf renderiza [[writers]]; sem seleção, usa o padrão do modelo (loopback de host único). Tanto os destinos de scrape quanto de escrita são visíveis e editáveis na saída.
7. **Gerar configuração**: por motor, um rascunho config_versions é criado (status=generated, nunca direto para ativo): o motor snmp gera snmp.yml + a configuração de scrape do vmagent em par (a validação de fechamento de referências exige que a instância exportadora de destino já tenha o snmp.yml desse módulo, portanto snmp.yml primeiro); o telegraf gera uma configuração de coleta com inputs.snmp; o categraf gera a seção writers da configuração principal mais a configuração externa do plugin transportador (conf/input.snmp/snmp.toml). Rascunhos podem ser editados e validados posteriormente no assistente de implantação.
8. **Entregar**: cinco verificações pré-entrega (hash de conteúdo, versão ativa inalterada por outros, confirmação de diferença não-linha-de-base, confirmar em dobro alterações de exclusão/classe de autenticação, verificação do método de aplicação), depois o portão de bloqueio da matriz de aplicação. A configuração de scrape do vmagent não é sobrescrita por inteiro — apenas seções de job gerenciadas pela plataforma são adicionadas/atualizadas (identificadas por job_name); todos os outros jobs existentes no destino (incluindo os escritos manualmente) são mantidos, o arquivo no local recebe backup antes da entrega (últimos 5, rotativo), e a entrega só conta como aplicada após validade YAML + recarregamento bem-sucedido. Após aplicar, o veredito do plano de dados decide (cada instância alvo up + amostras de negócio chegando). Ordem de entrega (motor snmp): configuração de scrape do vmagent primeiro, esperar aplicar, depois snmp.yml; entrega reversa ou simultânea é bloqueada. Módulos de ciclo lento (amostragem ≥300s) recebem janelas de veredito baseadas em seu próprio ciclo, e a nota do veredito diz "ciclo lento em andamento" — isso é uma regra de espera, não uma falha.

</details>

<a id="sec-overview"></a>
<details>
<summary><b>Visão geral da plataforma (/overview)</b></summary>



- Uma tela: contadores ao vivo e listas de anomalias para hosts/instâncias/pedidos/desvio de configuração/backups, de GET /api/overview (agregação real; vazio quando não há dados, nunca fabricado).
- O cartão "desvio de configuração" salta para a página de gerenciamento de configurações para detalhes.

</details>

<a id="sec-deploy-center"></a>
<details>
<summary><b>Centro de implantação (/deploy-center)</b></summary>


- O centro de implantação faz apenas "progresso + registros": a lista de pedidos mostra número do pedido, tipo, destino (host · componente), uma barra de progresso ao vivo (passos x/y, atualizando automaticamente enquanto em andamento, mesmo componente da página de cluster), status e horários de início/fim; as ações na linha são apenas detalhes dos passos, repetir passo com falha e rollback de todo o pedido. Pedidos não são criados aqui: atualização/atualização de configuração/desconexão passam por ações em nível de instância no registro de hosts, instalações pelo assistente de implantação, e saídas de configuração mais reconciliação de desvio são vistas/iniciadas por host na página de detalhe do host.
- Entregar uma versão cuja matriz de aplicação não está verificada (pending_verify) retorna 422.
- Rollback de todo o pedido ("Rollback de todo o pedido" na linha do pedido): prévia primeiro — por host e componente, a versão/configuração para a qual retornará e motivos para não fazer rollback (sem versão anterior, alterações posteriores etc.); na confirmação, um pedido de rollback é criado e executado (POST /api/deploy-orders/:id/rollback). Um pedido de rollback não faz auto-rollback.
- Atualização com configuração: ao criar um pedido de "atualização" de instância no registro de hosts, você pode carregar escolhas de configuração — a prévia de atualização lista diferenças entre modelo novo e antigo item a item; marque quais diferenças transferir, as não marcadas mantêm valores antigos. Dois modos de comparação: três vias quando a renderização do modelo original da configuração atual pode ser rastreada (separa edições manuais de alterações do modelo); duas vias caso contrário (lista cada diferença entre a configuração atual e o novo modelo, padrão manter o conteúdo atual). Na confirmação, o pedido de atualização é criado: a nova configuração é escrita após a troca do binário e antes de iniciar a nova versão, e só se torna ativa após todos os três passos de veredito passarem; qualquer falha de passo primeiro escreve de volta a configuração antiga, depois restaura o binário antigo; se a restauração falhar, um pedido de rollback de todo o pedido é criado automaticamente.
- Portão de backup pré-ação: pedidos de instalação, rollback de todo o pedido, ciclo de vida e atualização de configuração fazem um backup da plataforma (tipo "pre-action") antes da criação do pedido execute; falha de backup rejeita o pedido imediatamente (503 pre_action_backup_failed) — nunca executar em estado com falha. dry_run não o dispara.
- Mutex em andamento da mesma instância: se o mesmo componente no mesmo host já tiver um pedido de instalação/atualização/desinstalação em andamento (ainda não terminal), criar um novo pedido para o mesmo slot é rejeitado (409 order_inflight_conflict, nomeando o pedido em andamento) — componentes de dependência também estão dentro da superfície do mutex (ex.: enquanto um pedido promtail está em andamento, sua dependência loki não pode ser aposentada primeiro). Crie o pedido após o em andamento terminar; reenviar o mesmo plano ainda passa pela repetição idempotente e não é um conflito; pedidos dry_run não participam.
- Fallback de modelo para primeiras instalações sem configuração: quando um pedido de instalação não carrega versão de configuração, componentes com modelo de assistente recebem uma configuração padrão renderizada pela plataforma escrita e entregue (para que contêineres não entrem em loop de falha por arquivo de configuração ausente). Se o arquivo já existir no host: idêntico byte a byte ao modelo atual → aceito como presente; uma renderização antiga de modelo da plataforma não ativada sob gerenciamento de versões de configuração → atualizada automaticamente para o modelo atual (recibo do passo marcado template_refreshed); configurações fornecidas pelo operador e arquivos sob uma versão ativa nunca são sobrescritos.
- Desinstalação/desconexão (aposentar): a aposentadoria de instância passa por um pedido de ciclo de vida; após a aposentadoria, a integração de configuração sai em sincronia (marcada como aposentada na lista de gerenciamento de configurações, não mais na reconciliação de desvio).
- Relatório de implantação: após cada pedido concluir, seu relatório de implantação (componente/host/versão/resumo do resultado) pode ser exportado do centro de implantação.
- Caminhos de artefatos para pedidos de ciclo de vida são obrigatórios no momento execute; sha256 é calculado na criação do pedido e reconciliado contra o digest bloqueado no registro de versões.
- Área de reciclagem (destinos de rollback): rollback de todo o grupo roda por grupo na página de implantação em cluster (com contexto de veredito de todo o grupo); desinstalação/aposentadoria passa por "Desconectar" na linha da instância no registro de hosts (opcionalmente apagando dados também); rollback de versão de configuração roda por versão na página de gerenciamento de configurações.
- Prévia de plano e pedido de instalação acontecem no assistente de implantação; a prévia de plano não é persistida, e esta página não tem lista histórica de planos.
- Ações em nível de instância (linhas expandidas no registro de hosts e na tabela de instâncias do detalhe do host): cada linha tem "Atualizar", "Atualização de configuração" e "Desconectar" — atualizar escolhe uma versão de destino do registro (desabilitado com nota "já é a mais recente" quando não existe versão superior); atualização de configuração escolhe o alvo de configuração e a versão dessa instância para entregar; desconectar é um pedido de desinstalação (opcionalmente apagando dados). Todos os três criam pedidos pelo motor de pedidos, depois saltam para o centro de implantação para progresso.

</details>

<a id="sec-cluster"></a>
<details>
<summary><b>Implantação em cluster (/cluster-deploy)</b></summary>



- Assistente em passos para construir um cluster (três passos, cada um revisável, estado preservado): passo 1 escolher hosts (nenhum host marcado = não pode prosseguir); passo 2 atribuir papéis (composição por linhas de papel: vmstorage/vminsert/vmselect/vmauth, marque papéis por host; vmauth é obrigatório e marcado por padrão no primeiro host; conflitos de porta sinalizados na hora); passo 3 definir parâmetros e confirmar o pedido (nome do grupo, uma versão bloqueada para todo o cluster, modo de implantação/execução, conta/senha do vmauth, confirmação de escala; contagem de shards = número de hosts de armazenamento, fator de replicação derivado automaticamente — 2 quando hosts de armazenamento ≥2, 1 para host único). Não há passo de modelo/perfil: o que você vê é o que é pedido; após o pedido, pedidos por nó executam como um lote.
- vmauth é obrigatório: ele pousa com o cluster na implantação de todo o cluster; também pode ser implantado isoladamente como instância normal para vmagent/vmalert escolherem como entrada remoteWrite. Após a implantação de todo o cluster, o vmauth se registra automaticamente como fonte de dados, e o veredito do cluster só fica verde após escritas reais e consultas reais por ele passarem.
- Todo o cluster, um pedido: entrega do grupo = subpedidos por nó executados como um lote; se qualquer nó do grupo falhar, todo o grupo não é entregue. Rollback é uma ação "Rollback de todo o grupo" na lista de grupos (membros aposentados um a um, dados mantidos). Após a implantação, a plataforma executa automaticamente um veredito de todo o cluster (linha do grupo marcada "auto"); também pode ser reexecutado manualmente.
- Veredito do cluster = quórum online + cobertura completa de shards + fator de replicação atendido; se o estado de qualquer nó for desconhecido, todo o grupo não é julgado saudável (desconhecido nunca é verde). Parar um nó de armazenamento torna o veredito não verde e nomeia os shards descobertos; volta a verde após a recuperação.
- Expansão (scale-out): dados antigos não rebalanceiam automaticamente após adicionar nós de armazenamento; a expansão precisa de uma janela manual. Antes da entrega há um passo de "confirmação de anotação de expansão"; sem confirmação, a API bloqueia com 422.
- Isolamento por grupo: cada grupo tem uma base de isolamento (primeiro grupo 0, depois incrementando); portas deslocam pela base (+100/grupo), nomes de contêiner/diretório/unit carregam sufixo de grupo, de modo que vários clusters podem coexistir em um host; grupos existentes mantêm base 0, inalterados.
- Pré-requisito: componentes de cluster no registro (vmstorage/vminsert/vmselect/vmauth) devem estar totalmente registrados no registro de componentes (seed) primeiro; a página bloqueia com um aviso se algum estiver ausente.
- Regras de parâmetros: fator de replicação (-replicationFactor) é definido no lado vminsert, ≤ contagem de shards; contagem de shards = número de nós com papel de armazenamento, calculada automaticamente; colocalização = vários papéis em um host.
- Regras de campos do formulário: versão do cluster = todos os quatro componentes bloqueados em uma versão, escolhida uma vez; canal de implantação = um canal para todo o grupo (docker ou systemd); modo de execução execute = entrega real, dry_run = pré-verificação real + somente leitura (nada pousa nos hosts).
- Atualização contínua de todo o cluster: "Atualizar todo o grupo…" na linha do grupo, escolha uma versão de destino, e todo o cluster rola nó a nó bloqueado em uma versão (o nó contendo a entrada vmauth rola por último; dentro de um nó storage→insert→select→auth). Cada nó deve passar na sondagem antes de avançar; qualquer falha de nó para a rolagem e mostra o estado de versões mistas como está. Após uma rolagem parada ou concluída, "Rebaixar para a versão pré-atualização" rola todo o cluster de volta em reverso a partir do snapshot pré-rolagem. Uma rodada de veredito roda automaticamente após a atualização concluir.

</details>

<a id="sec-nightingale"></a>
<details>
<summary><b>Implantação em grupo do Nightingale (chave do componente: nightingale)</b></summary>


- O Nightingale não usa instalação simples: grupos devem ser criados pelo endpoint de grupo (um pedido de instalação puro é bloqueado com aviso para usar criação de grupo) — MySQL + Redis + o próprio Nightingale, três serviços em um pedido, vivendo e morrendo juntos, rollback de todo o grupo.
- Parâmetros do grupo: host de destino, versão, modo de execução (dry_run/execute), senha de administrador (obrigatória, ≥8 caracteres, senha padrão oficial proibida — o administrador é criado com esta senha na primeira inicialização com semântica de troca forçada), senha MySQL (opcional; gerada pela plataforma e armazenada como perfil de credencial), fonte de dados VM (escolhida explicitamente da lista de fontes de dados, usada para registrar a fonte de dados de métricas do Nightingale dentro do grupo).
- Tabelas são criadas automaticamente na primeira inicialização; após a implantação, a fonte de dados VM se registra automaticamente no Nightingale (selecionável lá diretamente para gráficos e alertas). O nome padrão do grupo é host-<número do host>; criar outro grupo no mesmo host colide no nome — altere o nome do grupo e tente novamente.
- A aposentadoria passa pelo rollback de todo o grupo: os três serviços se aposentam um a um e são verificados parados e vazios antes que a marca "rollback concluído" pouse.

</details>

<a id="sec-hosts"></a>
<details>
<summary><b>Hosts e detalhe do host (/hosts)</b></summary>


- Integração de hosts, instalação do Docker e status vivem aqui; listas de comandos de instalação do Docker vão para logs de tarefas e auditoria.
- O estado da instância renderiza como sintetizado a partir de quatro fontes, como está; a auditoria pode ser filtrada por tipo de objeto host.
- A página de hosts armazena apenas referências de credenciais; perfis de credenciais são gerenciados na página "Credenciais".
- A instalação do Docker é uma tarefa de minutos: após o número da tarefa retornar, acompanhe progresso e cauda do log no centro de tarefas; aprofunde-se em passos e recibos pelo centro de tarefas pelo número do pedido de implantação.

</details>

<a id="sec-devices"></a>
<details>
<summary><b>Dispositivos (/devices)</b></summary>


- Importação CSV: linhas com erro são mostradas uma a uma, nunca uma falha silenciosa de todo o lote.
- O intervalo de coleta em nível de dispositivo é um padrão; intervalos reais caem em níveis de tráfego/status/integridade/vizinhos nas camadas de conjunto de seleção e módulo.
- Limite: ações em lote de dispositivos POST /api/devices/batch não têm painel nesta página.
- A apresentação atual é a lista mínima de dispositivos; paginação/filtragem/exportação CSV não estão nesta página.
- Habilitação SNMP com um clique via SSH (ação na linha "Habilitar via SSH"): primeiro crie uma credencial SSH na página de credenciais (chave privada device_config_ssh / ssh_password), escolha a credencial na gaveta e vincule o dispositivo → "Detectar marca e estado SNMP" (sondagem somente leitura identifica automaticamente a marca; impressão digital do host registrada na primeira vista, comparada estritamente depois) → preencha a community v2c ou usuário/autenticação/criptografia v3 mais nome/local/contato do sistema → "Pré-visualizar comandos completos" e verifique-os um a um (alterar parâmetros exige nova prévia) → "Habilitar com um clique" (código de confirmação de alto risco) → eco por comando, parar no erro sem repetir, por fim um GET SNMP real de sysDescr com os novos parâmetros — apenas aprovação conta como habilitado. Dez marcas: Linux genérico (net-snmp, instala automaticamente o pacote se ausente, verificado em hardware real), Huawei/Cisco/H3C/Juniper/Arista/Fortinet/MikroTik/Dell/HPE (comandos verificados linha a linha contra referências oficiais de comandos dos fornecedores; marcas sem verificação em hardware real são marcadas "pendente de calibração em produção" na interface — verifique os comandos completos em um dispositivo de teste antes do uso em produção). A auditoria registra apenas IDs de credenciais e hashes de comandos, nunca senhas.

</details>

<a id="sec-components"></a>
<details>
<summary><b>Registro de componentes e versões (passo 2 do assistente de implantação "Registro de versões")</b></summary>


- A biblioteca de componentes deixou a navegação de nível superior: registro de componentes/versões/artefatos e gerenciamento de versões vivem na gaveta "Registro de versões" ao lado do passo 2 "Escolher versões" no assistente de implantação; o endereço antigo /components redireciona para o assistente e abre essa gaveta. A visão de registro apenas apresenta registro e versões; não implanta diretamente.
- Política de canais do Alertmanager: atualmente apenas e-mail / Webhook (limite da fase 1, outros canais não integrados); o título da gaveta do componente declara apenas seu propósito, a política de planejamento é registrada apenas aqui.
- O gerenciamento de versões segue VS-1: alterar a versão padrão = exatamente uma inversão + auditoria. Cobertura do canal Docker e digests oficiais de imagens estão no livro-razão interno.

</details>

<a id="sec-prometheus"></a>
<details>
<summary><b>Prometheus (chave do componente: prometheus)</b></summary>


- Um componente de extensão da plataforma, distinto da configuração de scrape do vmagent: seu próprio arquivo de configuração é prometheus-server.yml (a configuração de scrape do vmagent é prometheus.yml — sem colisão de nomes); versão padrão v3.16.0, implantável via docker e systemd.
- Uso: no assistente de implantação, marque prometheus como qualquer componente → escolha a versão → escolha hosts → escolha o canal → edite sua configuração no passo 5 (global/scrape_configs/remote_write/rule_files e outras seções de nível superior) → salve o rascunho e valide (tem validação de configuração dedicada: campos de nível superior ou formatos de seção errados são nomeados com números de linha) → crie o pedido e entregue.
- Endpoint de integridade /-/healthy (9090); após a implantação, registra-se automaticamente como fonte de dados (tipo Prometheus) e pode ser escolhido pelo vínculo do grafana como fonte de dados de métricas; o vmagent pode fazer remote-write nele, após o que a sondagem na página de fontes de dados deve mostrar up.
- Observação: alterações de configuração passam por pedidos de atualização de configuração (backup automático antes do pedido; falha de backup rejeita o pedido); arquivos de regras referenciados por rule_files devem existir no caminho pousado no host de destino — isso é por sua conta.

</details>

<a id="sec-categraf"></a>
<details>
<summary><b>Categraf (chave do componente: categraf)</b></summary>


- Um componente formal: selecionável no assistente de implantação, canais docker / systemd na mesma cadeia que outros componentes; intervalo de coleta padrão de 60 segundos.
- O passo de configuração do assistente escreve a configuração principal config.toml (modelo da plataforma): [global] recebe o hostname escolhido, providers=["local"]; [[writers]] padrão para o primeiro host :8428 — altere para o alvo de escrita real; a seção [http] habilita escuta em :20090, endpoint de integridade /metrics (a regra de integridade é registrada como a-verificar até a sondagem ao vivo preenchê-la; a plataforma não finge que está verificada).
- As seções ibex e heartbeat do Nightingale precisam do endereço do servidor n9e, que a plataforma não fixa no código: ambas as seções estão desligadas e o endereço vazio no modelo; preencha-os quando necessário.
- A configuração do plugin SNMP ainda é produzida por dispositivo na página "Geração de configuração" (conf/input.snmp/snmp.toml), uma linha separada de implantar o próprio componente: sob systemd, a configuração do plugin pousa no mesmo diretório da configuração principal e carrega pelo provedor local; sob docker, apenas o arquivo de configuração principal é montado hoje, e a configuração do plugin deve ser colocada no /etc/categraf/input.snmp/ do contêiner separadamente (lacuna conhecida).
- Linhas de versão (v0.5.24/v0.5.23/v0.5.22/v0.5.19) estavam todas pendentes de verificação no registro; pedidos só abrem após o digestfill preencher os digests de imagem/ativo.

</details>

<a id="sec-grafana-pack"></a>
<details>
<summary><b>Pacote de painéis de componentes da plataforma Grafana (entregue automaticamente ao implantar o grafana)</b></summary>


- Quando o grafana é implantado com uma fonte de dados de métricas vinculada, a plataforma gera o pacote de painéis "Platform components" junto ao provisionamento da fonte de dados, pousando na pasta Grafana "Platform components" (entrega por provedor de arquivos). Painéis de dispositivos usam o canal de painel de dispositivo da página MIB; os dois nunca se misturam.
- Quais painéis são incluídos depende de duas coisas: o formato do backend por trás da fonte de dados de métricas (VictoriaMetrics de nó único / cluster VM / Prometheus) mais componentes rodando no mesmo host ou no mesmo pedido que o grafana (vmagent/vmalert/prometheus) — componentes ausentes significam painéis ausentes.
- Painéis referenciam a fonte de dados pela variável de dashboard DS_METRICS, nunca um uid ou endereço fixo; uids carregam o prefixo fixo mibui-plat-, e reimplantar sobrescreve o mesmo uid. Arquivos antigos no diretório de painéis são limpos antes da entrega, de modo que alterações de composição (componente offline, mudança de formato do backend) não deixam painéis obsoletos.
- Grafana sem fonte de dados de métricas vinculada: todo o pacote é ignorado, o motivo é escrito no detalhe do pedido de implantação, e o pedido não é bloqueado. Para os painéis desenharem curvas, o /metrics desses componentes já deve estar sendo coletado (scraped) na fonte de dados escolhida.

</details>

<a id="sec-credentials"></a>
<details>
<summary><b>Credenciais (/credentials)</b></summary>


- Perfis nomeados; texto simples na entrada, criptografado em repouso, mascarado na saída; altere um perfil uma vez e cada referência acompanha.
- Rotação ("Rotacionar" na linha do perfil): rotação com estado em três passos — primeiro teste a conectividade com a nova senha contra dispositivos/instâncias que referenciam o perfil; apenas troque as referências após o teste passar, mantendo a senha antiga por 24h para rollback com um clique; se o teste falhar, nada troca e os objetos com falha são nomeados. Toda a rotação é auditada. Edições simples (não rotação) têm efeito imediato sem teste — use rotação para credenciais importantes.
- Credenciais SNMP são somente leitura em toda a plataforma; senhas v3 são cargas de slot secreto (#auth/#priv registram apenas slots de chave).
- Communities de escrita / permissões de escrita não podem virar perfil; uma string de community é material somente leitura e nunca é ecoada após virar perfil.
- Ao editar um perfil, deixar segredo/senha vazio mantém o valor atual; chaves privadas SSH aceitam texto PEM OpenSSH completo; senhas SSH são um paliativo — prefira chaves privadas; credenciais api_token não suportam rotação com estado, edite o perfil diretamente.
- Inspeção de credencial = um único GET sysUpTime.0 para cada dispositivo que referencia o perfil; alterações de classificação são auditadas.

</details>

<a id="sec-mib"></a>
<details>
<summary><b>Biblioteca MIB e árvore OID (/mib-library, /mib-oid)</b></summary>


- Pacotes MIB devem passar por três validações — sintaxe, completude de IMPORTS, definições de objetos; pacotes com falha nunca entram na árvore OID. A árvore OID projeta apenas pacotes verificados e seeds predefinidos; a proveniência da seleção é vendor_mib | rfc | measured.
- Importação da biblioteca MIB: arquivos soltos via POST /api/mib-packages, pacotes zip via POST /api/mib-packages/import; marcas verificadas por faixa de número empresarial (Huawei 2011 / H3C 25506 / Cisco 9).
- A lista negra protege contra tabelas enormes / walks de árvore inteira (raízes de subárvore em e abaixo de mib-2 são sempre bloqueadas); testes ao vivo de ponto único usam as credenciais do perfil do dispositivo (sem preenchimento manual), e classificações de falha para OIDs errados/acertos na lista negra são registradas como estão.
- Enviar um pacote MIB = reenviar uma nova versão na atualização; versões antigas são mantidas. A árvore OID é construída a partir de resultados de compilação, distinguindo escalares/tabelas com INDEX mostrado segmento a segmento; o sufixo de instância escalar .0 está sempre presente.
- Com uma biblioteca MIB vazia, importe arquivos acima (.mib/.my/.txt ou .zip), ou registre um diretório via "Fonte de varredura" — a varredura pré-visualiza primeiro e só ingere após confirmação; clique em um cartão de pacote de versão para detalhes em nível de arquivo e lacunas.

</details>

<a id="sec-templates"></a>
<details>
<summary><b>Ativos de modelo (aposentado)</b></summary>

- A página apenas registrava, nunca renderizava, com zero referências ao sistema de modelos de geração de configuração/assistente; a entrada da barra lateral e a página foram removidas. Tabelas de registro e APIs do backend permanecem como estão (0 linhas); restaurá-la precisa de um novo projeto.

</details>

<a id="sec-quality"></a>
<details>
<summary><b>Qualidade de coleta (/quality)</b></summary>


- Conectado a GET /api/quality/silent-devices e POST /api/health/synthesis/run; silêncio é julgado como síntese de quatro fontes "fonte 4 frescor dos dados" = down.
- Regra: consumir a rodada mais recente de síntese de quatro fontes, sem julgamento separado; lista vazia ≠ sem silêncio — sem registro de síntese, available=false e uma rodada de síntese de integridade deve rodar primeiro.
- Instância de componente silenciosa = implantada com plano de dados da fonte 3 down (up=0 continuamente além dos ciclos limite); dicas de série ausente reutilizam o seletor já evidenciado durante a síntese (Detail.selector + samples=0), sem segundo julgamento por consulta.
- Limites: caso especial de queda de contagem de amostras >30%, caso especial de rollback de sysUpTime com classificação estruturada de falha, e agendamento periódico em segundo plano ainda não estão conectados.

</details>

<a id="sec-logs"></a>
<details>
<summary><b>Logs (/logs)</b></summary>


- Conectado a L1 POST /api/logs/search (platform / deploy / task, janela de tempo ≤90 dias, nível, AND multitermo, page_size ≤500, cursor keyset); proteções de varredura platform≤20000 / deploy≤2000 / task≤20000.
- Limite (WP-08): fragmentação mensal de syslog de dispositivo e FTS5 ainda não estão conectados; filtros device_id / group_id / severity_max / facility / program ainda não são suportados.

</details>

<a id="sec-events"></a>
<details>
<summary><b>Centro de eventos (/events)</b></summary>


- Filtragem e paginação somente leitura; a API de marcar como lido está fora do contrato atual. Campos de filtro correspondem a parâmetros da API: kind (tipo de evento, ex.: deploy_failed), severity (info/warn/error), read, from/to (janela de tempo).
- O lado de leitura lê apenas platform_events (implantação/backup/integridade e outros eventos da plataforma), estritamente separado de relatórios de preenchimento do Agent (agent_events), fluxos de tarefas (task_events) e Traps SNMP. Conexão de produtores: motor de implantação (uma linha por falha real de pedido), backup (uma linha para cada sucesso/falha), síntese de integridade (uma linha por rodada concluída).

</details>

<a id="sec-audit"></a>
<details>
<summary><b>Auditoria (/audit)</b></summary>


- Logs de auditoria são apenas acréscimo (append-only): a API de consulta não tem entrada de atualização/exclusão, e esta página não tem entrada de edição.
- Escopo registrado: criação de pedidos e transições de estado, entrega e adoção de configuração, criação de perfil/rotação/inspeção de credenciais, aposentadoria de instâncias e rollback de todo o grupo, confirmações de operações de alto risco, armação de backup e restauração, login e alterações de conta — todas as operações de escrita totalmente auditadas (quem, quando, em qual objeto, o que foi feito, resultado).
- Uso: filtre por tipo de objeto (ex.: host / deploy_order / credential) e ação, pagine de volta no tempo; exporte o resultado do filtro atual para retenção ou entrega de auditoria. A auditoria é uma superfície de evidências somente leitura: nenhuma operação de negócio na página reescreve linhas de auditoria existentes.

</details>

<a id="sec-tasks"></a>
<details>
<summary><b>Centro de tarefas e detalhe da tarefa (/tasks)</b></summary>


- Tarefas são enfileiradas pelo motor de execução; na reinicialização do executor, a reconciliação de inicialização julga tarefas restantes para estados terminais; fonte de eventos task_events (seq monotônico), reconexão preenche por last_seq.

</details>

<a id="sec-setup"></a>
<details>
<summary><b>Primeira inicialização (/setup)</b></summary>


- Dois passos: definir a chave mestra da plataforma → criar a conta de administrador. Outros recursos ficam indisponíveis até ambos concluírem; depois, esta entrada do assistente fecha permanentemente e você pousa na visão geral.
- O texto simples da chave mestra é mostrado apenas uma vez: exporte e salve imediatamente, armazenado separadamente dos backups; perdê-la torna as credenciais irrecuperáveis.

</details>

<a id="sec-settings"></a>
<details>
<summary><b>Configurações (/settings)</b></summary>


- Operações de escrita conectadas: criar backup POST /api/backups, armação de restauração POST /api/backups/:id/restore (parar-e-trocar arquivos), criar/editar/desabilitar conta POST/PUT/DELETE /api/users.
- Código de confirmação de operação de alto risco (o cartão "Código de confirmação de operação de alto risco" na página de configurações): no modo sem login, operações de alto risco como aposentadoria, rollback de todo o grupo, rollback de configuração e restauração de backup exigem um código de confirmação secundário (protegendo contra chamadas equivocadas por script). O código é configurado no lado do servidor pelo implantador (MIBUI_DANGER_CONFIRM_CODE); inseri-lo na página de configurações o mantém apenas nesta sessão de página (limpo ao fechar), e ele é anexado automaticamente ao executar operações de alto risco.
- Regra de restauração de backup: restauração = parar-e-trocar arquivos. A API verifica sha256, faz automaticamente um backup pré-restauração, gera o script de restauração e define o estado de restauração pendente; a troca de arquivos e a reinicialização são feitas pelo script enquanto parado. O arquivo de chave mestra não é empacotado nos backups (a descriptografia de credenciais após a restauração depende da chave mestra original, que deve ser mantida separadamente dos backups).
- Backups agendados (cartão "Backup agendado e diretório de backup" da página de configurações): snapshots do banco de dados da plataforma em intervalos, mantendo apenas os N mais recentes; com "backup automático antes de ações importantes" ligado, um backup é feito automaticamente antes de pedido de implantação / rollback de todo o pedido / execução de desinstalação; restauração com um clique = após armar, a plataforma troca automaticamente o banco de dados na próxima inicialização (backup prévio automático primeiro), e a armação pode ser revogada (DELETE /api/backup-restore/pending). Três regras de backup: backups agendados e pré-ação mantêm apenas os N mais recentes, os mais antigos são excluídos automaticamente; backups manuais e backups pré-restauração nunca são excluídos automaticamente. As próprias configurações de backup vivem no banco de dados da plataforma, de modo que restaurar um backup antigo também restaura as configurações daquela época.
- Limites: salvamento de configurações globais SPEC B15 (limites/concorrência/retenção/health_policies) e exportação/rotação independente da chave mestra ainda não estão conectados.

</details>

<a id="sec-backup"></a>
<details>
<summary><b>Backup e restauração (página de configurações)</b></summary>


- Três tipos de backup: **backups agendados** (cartão "Backup agendado e diretório de backup" da página de configurações, snapshots do banco de dados da plataforma em intervalos), **backups pré-ação** (feitos automaticamente antes de ações importantes como pedido de instalação / rollback de todo o pedido / desinstalação / atualização de configuração; falha de backup rejeita o pedido, veja Centro de implantação), **backups manuais** ("Criar backup" na lista de backups). Mais o **backup pré-restauração**: feito automaticamente quando a armação de restauração executa.
- Retenção: backups agendados e pré-ação mantêm cada um apenas os N mais recentes (alterável no cartão de configurações; valor atual da plataforma 1), os mais antigos são excluídos automaticamente; backups manuais e pré-restauração nunca são excluídos automaticamente — limpe-os manualmente na lista de backups.
- Restauração = armar a troca do banco de dados: clicar em "Restaurar" em uma linha de backup a arma — a API verifica o sha256 do backup, faz automaticamente um backup pré-restauração, gera o script de restauração e define o estado "restauração pendente"; a troca real de arquivos acontece na próxima inicialização da plataforma enquanto parada (parar-e-trocar), após o que a plataforma está no estado da época do backup. A armação pode ser revogada (DELETE /api/backup-restore/pending); após a revogação, a próxima inicialização entra no banco de dados existente como de costume. Toda a restauração é auditada e registrada como eventos da plataforma.
- A chave mestra não é empacotada nos backups: backups contêm apenas o banco de dados da plataforma; a descriptografia de credenciais após a restauração depende do arquivo de chave mestra original, que deve ser mantido separadamente dos backups (veja "Primeira inicialização"). Configurações de backup vivem no banco de dados da plataforma, de modo que restaurar um backup antigo também restaura as configurações de backup daquela época.

</details>

<a id="sec-version-tool"></a>
<details>
<summary><b>Ferramenta de preenchimento de digest de versão (comando de operações)</b></summary>


- Linhas digest_pending em versões de componentes podem ser preenchidas offline com a ferramenta: backend/cmd/digestfill calcula sha256 a partir de fontes oficiais e o registra (apenas digests reais calculados pela ferramenta são escritos; se não puder calcular, a linha permanece pendente — nunca fabricada).

</details>

<a id="sec-datasources"></a>
<details>
<summary><b>Fontes de dados (página "Fontes de dados" do grupo Ops)</b></summary>


- Fontes de dados são entidades de primeira classe: nome, tipo (VictoriaMetrics/Prometheus/VictoriaLogs/Loki), endereço de consulta, endereço de escrita, autenticação, notas. Duas origens:
  - **Registro externo**: "Adicionar fonte de dados" na página de fontes de dados registra uma fonte de dados externa existente; para tipos de métricas, um endereço de escrita vazio deriva do endereço de consulta + /api/v1/write. Ela é sondada uma vez imediatamente após o registro.
  - **Implantada pela plataforma**: vmauth, VictoriaMetrics de nó único, vmselect, vminsert, Prometheus, VictoriaLogs e Loki implantados pela plataforma se registram automaticamente após a implantação (origem marcada "platform-deployed"), com endereços seguindo endpoints de instâncias; tais linhas só podem ter notas editadas e não podem ser excluídas aqui (removidas automaticamente com a desinstalação da instância).
- O estado deriva apenas de sondagem: disponível (consulta em tempo real/endpoint de integridade sondado com sucesso), não confirmado (ainda não sondado, ou o endpoint exige autenticação — a sondagem não carrega credenciais, o estado permanece cinza), inacessível (sondagem falhou, motivo anotado). A plataforma sincroniza + sonda a cada 2 minutos; a página oferece "Sincronizar e sondar" manual ou "Sondar" por linha.
- Uso: o alvo de escrita do vmagent, a fonte de dados do vmalert e as fontes de dados de métricas/logs do grafana selecionam todos desta única lista (o "vincular fonte de dados" no passo de configuração do assistente de implantação). Se nenhuma fonte de dados adequada existir no seletor, clique em "Adicionar fonte de dados" para registrar uma externa existente na hora; ela se seleciona automaticamente e salva o vínculo, sem necessidade de sair do assistente.
- O vmagent não recebe mais victoria-metrics completado à força: implantar o vmagent instala apenas ele mesmo; o alvo de escrita é escolhido das fontes de dados no passo de configuração, ou o padrão do modelo (loopback de host único) se aplica, e vínculos podem ser adicionados depois no gerenciamento de configurações seguidos de reimplantação.
- Limites: uma fonte de dados ocupada por vínculos de componentes não pode ser excluída (desvincule primeiro); remoteWrite/remoteRead do vmalert não seguem vínculos de fontes de dados (em formato de cluster, a escrita de volta do estado usa o plano de escrita, um par diferente do plano de consulta); vínculos de fontes de dados do grafana têm efeito por arquivos de provisionamento escritos no momento da implantação do grafana — após alterar vínculos, reimplante o grafana.

</details>

<a id="sec-panel-builder"></a>
<details>
<summary><b>Construtor de painéis (página "Construtor de painéis" do grupo Ops)</b></summary>



- Uso: nomeie a construção → escolha uma fonte de dados de métricas registrada → selecione dados → "Gerar painéis" → "Pré-visualizar" para ver gráficos → "Salvar construção" → em "Entregar ao Grafana", escolha a instância grafana de destino e a credencial, leia e selecione sua fonte de dados → "Entregar". Construções podem ser reeditadas e reentregues, sobrescrevendo o mesmo dashboard pelo mesmo uid sem duplicatas.
- Duas formas de selecionar dados: ① métricas de componentes — a lista de métricas é consultada ao vivo da fonte de dados escolhida agrupada por job (nomes de jobs de scrape da plataforma são nomes de componentes); apenas marque nomes de métricas. ② métricas de dispositivos SNMP — escolha um dispositivo, depois marque OIDs da tabela de mapeamento de painéis MIB (a mesma tabela e construção do gerador de painéis de dispositivos panelgen).
- PromQL é montado pela plataforma: métricas simples como `metric{job="component"}`; contadores (`*_total`/`*_count`) envolvidos automaticamente em `rate(...[4m])` (janela derivada do intervalo de scrape de 60 segundos); painéis SNMP montados por formato da tabela de mapeamento (classe rate rate×8, classe status valores brutos com nomes de enum traduzidos). Cada painel na lista mostra seu PromQL final.
- Prévia: a plataforma executa query_range diretamente contra a fonte de dados; painéis sem dados ou fonte de dados não sondável declaram o motivo por painel — sem gráficos vazios. Antes da entrega, a plataforma executa uma consulta instantânea por painel novamente; qualquer painel sem dados bloqueia todo o pedido pelo nome — gráficos vazios nunca são enviados.
- Limites: verificações de dados de prévia e pré-entrega não carregam credenciais da fonte de dados (mesma regra da sondagem) — se o endpoint da fonte de dados exigir autenticação, erros são relatados como estão; a entrega passa pela API do Grafana de destino com uma credencial escolhida do cofre de credenciais (chave de API ou "usuário:senha"). Painéis SNMP exigem que dados do dispositivo já estejam na fonte de dados escolhida (vmagent fazendo scrape do snmp-exporter e escrevendo-os); caso contrário, a prévia mostra sem dados e a entrega é bloqueada — comportamento esperado, não uma falha. O pacote de painéis de dispositivos (entrega de painéis de dispositivos na página MIB) é um canal existente separado coexistindo com o construtor.
- Regra de título: títulos de painéis Grafana carregam apenas o nome semântico (o nome de significado de negócio da métrica), nunca nomes de dispositivos/objetos — nomes de objetos vão em legendas e descrições de painéis; a única exceção são painéis de objeto único, intitulados "nome semântico · nome do objeto" (nome semântico primeiro). Títulos e descrições de dashboards carregam a lista de objetos selecionados. A prévia dentro da plataforma é de duas linhas (nome do objeto em cinza pequeno + nome semântico brilhante), o que não conflita com a regra do lado Grafana.
- Apresentação de vários dispositivos: a mesma métrica em vários dispositivos se mescla em um gráfico (a legenda distingue dispositivos), nunca um gráfico por dispositivo; com muitos dispositivos, o gráfico desenha apenas curvas TopN, o resto é listado na descrição do painel, e o aprofundamento em dispositivo único usa o canal de painel de dispositivo.

</details>

<a id="sec-states"></a>
<details>
<summary><b>Quatro cores de status</b></summary>


- OK (verde) / aviso (amarelo) / anormal (vermelho) / desconhecido (cinza); a legenda não é ladrilhada em nenhuma página — passe o mouse sobre qualquer distintivo de status para ver a referência de quatro cores. Desconhecido é sempre cinza; a plataforma nunca pinta o desconhecido de verde.

</details>

</details>
