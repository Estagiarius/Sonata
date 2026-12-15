package contracts

// SearchItem representa um registro normalizado no índice de busca global
// (Ctrl+K) e no retorno de consultas do grafo de vínculos (RF-CORE-02, RF-CORE-03).
type SearchItem struct {
	// ID é a chave única do item indexado (ex.: "task:12", "snip:4").
	ID string
	// Module identifica o módulo proprietário do registro.
	Module ModuleID
	// EntityType classifica a entidade ("task", "lesson", "note", "snippet", "file", "event").
	EntityType string // "task", "lesson", "note", "snippet", "file", "event"
	// Title é o título principal exibido na paleta de comandos.
	Title string
	// Snippet traz um trecho resumido usado tanto na exibição quanto na correspondência lexical.
	Snippet string
	// Tags lista rótulos associados para filtragem rápida.
	Tags []string
}

// SearchRegistry define o serviço de indexação e busca unificada acionado
// pela Paleta de Comandos (Ctrl+K, RF-CORE-02). Implementações devem respeitar
// estritamente RF-PSI-06, ignorando qualquer item clínico de ModHealthPsi.
type SearchRegistry interface {
	// Upsert indexa ou atualiza um item na busca global, ignorando automaticamente dados clínicos de ModHealthPsi (RF-PSI-06).
	Upsert(item SearchItem) error
	// Delete remove um item do índice global pelo seu identificador.
	Delete(id string) error
	// Query busca itens que correspondam a text até o limite especificado (RF-CORE-02).
	Query(text string, limit int) ([]SearchItem, error)
}

// LinkGraph define o grafo polimórfico de vínculos cruzados entre entidades de
// diferentes módulos, sustentado pela tabela entity_links (RF-CORE-03).
type LinkGraph interface {
	// Link cria um vínculo padrão entre uma entidade de origem e uma entidade de destino.
	Link(sourceType, sourceID, targetType, targetID string) error
	// LinkWithRelation cria um vínculo cruzado nomeando explicitamente a relação semântica.
	LinkWithRelation(sourceType, sourceID, targetType, targetID, relation string) error
	// GetLinks lista os itens vinculados à entidade identificada por entityType e entityID.
	GetLinks(entityType, entityID string) ([]SearchItem, error)
}
