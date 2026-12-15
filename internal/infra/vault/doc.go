// Package vault implementa a guarda do Cofre Clínico (módulo PSI): a barreira
// física que impede o acesso a dados de pacientes quando o volume criptografado
// dedicado não está montado e o temporizador de auto-lock por inatividade.
//
// # Criptografia e isolamento físico
//
// Os dados clínicos vivem em um volume externo obrigatório montado em
// /mnt/cofre_clinico (banco SQLCipher com AES-256 e arquivos criptografados,
// tipicamente exposto como dispositivo de mapeamento, ex.: /dev/mapper/...).
// Este pacote NÃO realiza criptografia: ele apenas verifica, lendo
// /proc/mounts, se o ponto de montagem existe em um dispositivo distinto do
// disco raiz "/". Montar o cofre no mesmo dispositivo da raiz é tratado como
// violação do isolamento, pois anularia a garantia de sigilo em repouso
// (RF-PSI-01).
//
// # Barreira clínica
//
// Enquanto IsMountedOnSeparateDevice retornar false (ou erro), a aba clínica
// deve permanecer bloqueada exibindo instruções para conectar o disco
// (RF-PSI-01). Falhas de leitura do arquivo de montagens devem ser tratadas
// como "bloqueado" (fail-closed). Nenhum serviço de indexação global ou
// cliente de IA pode ler o cofre (RF-PSI-06).
//
// # Auto-lock por inatividade
//
// MountGuard mantém o estado destrancado e o instante da última atividade.
// Após o período de inatividade (padrão: 5 min) a sessão é considerada
// expirada e o chamador deve trancar o cofre e limpar dados sensíveis da RAM
// (RF-PSI-03). Uma sessão expirada nunca é revivida por TouchActivity.
//
// # Concorrência
//
// Todos os métodos de MountGuard são seguros para uso concorrente: o estado
// mutável é protegido por um sync.Mutex. O relógio é injetável (nowFn) para
// permitir testes determinísticos.
package vault
