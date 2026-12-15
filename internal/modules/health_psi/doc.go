// Package healthpsi implementa o módulo Saúde & Psicologia (Alt+4) do TUI
// Workspace, atendendo aos requisitos RF-PSI-01 a RF-PSI-06.
//
// # Arquitetura em Dois Estados e Barreira de Privacidade Clínica
//
// O módulo impõe isolamento rígido entre dados clínicos sigilosos e dados
// pessoais do usuário, operando por padrão em modo fail-closed:
//
//   - Barreira arquitetural de IA e busca (RF-PSI-06): a struct Config omite
//     deliberadamente os contratos SearchRegistry e AIService. O pacote nunca
//     indexa pacientes ou evoluções clínicas na busca global (Ctrl+K) e jamais
//     envia conteúdo clínico ao cliente local Ollama.
//   - Isolamento físico e fail-closed (RF-PSI-01, RF-PSI-02): quando o ponto de
//     montagem externo (/mnt/cofre_clinico) está desmontado, em mesmo dispositivo
//     da raiz ou com Vault == nil, checkVaultStatus e Vault.Status retornam
//     VaultDiskMissing e a tela permanece no Estado A (bloqueado), impedindo
//     qualquer consulta clínica e zerando imediatamente estruturas em RAM. Com o
//     disco montado e trancado (VaultLocked), exige senha mestre para abrir o
//     banco SQLCipher (AES-256-GCM com Argon2id).
//   - Auto-lock de 5 minutos e limpeza de memória (RF-PSI-03): toda tecla no
//     Estado B aciona Vault.TouchActivity(), renovando a janela de 5 minutos;
//     ao expirar o temporizador, receber EvtVaultLocked ou acionar Ctrl+L,
//     syncVaultState e handleVaultLockedEvent zeram pacientes, sessões,
//     editores Markdown e buffers de senha em memória, retornando ao Estado A.
//   - Prontuários em Modo Zen (RF-PSI-04): no Estado B (VaultUnlocked), lista
//     pacientes exclusivamente por código/iniciais, controla comparecimento e
//     exibe/edita evoluções clínicas em Markdown com largura máxima de 78 colunas.
//   - Separação entre saúde pessoal e cofre clínico (RF-PSI-05): o submódulo
//     Minha Saúde Pessoal persiste sono, energia, humor, sintomas e medicação
//     em PersonalHealthStore (core.db), permanecendo acessível via atalhos s/h
//     mesmo com /mnt/cofre_clinico desmontado ou trancado, exibindo sparklines
//     de 7 dias e publicando contracts.EvtHealthEnergyLogged no EventBus para
//     calibrar a carga de tarefas no módulo TDAH (RF-CORE-04).
//
// # Isolamento Modular, Assincronicidade e Compatibilidade TTY
//
// O pacote não importa nenhum outro módulo de internal/modules/*, comunicando-se
// apenas via internal/contracts, EventBus e widgets de internal/ui/components.
// Desbloqueio Argon2id, leituras/gravações no cofre e persistência de saúde
// pessoal executam em tea.Cmd assíncronos (RNF-05) com operação 100% teclado
// (RNF-03), degradação graciosa (RNF-06) e sanitização estrita para ASCII,
// Box-Drawing e Block Elements (RNF-01, RNF-02).
package healthpsi
