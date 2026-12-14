package contracts

type SearchItem struct {
	ID         string
	Module     ModuleID
	EntityType string // "task", "lesson", "note", "snippet", "file", "event"
	Title      string
	Snippet    string
	Tags       []string
}

type SearchRegistry interface {
	// Upsert indexes or updates an item globally (ignores ModHealthPsi clinical data automatically).
	Upsert(item SearchItem) error
	Delete(id string) error
	Query(text string, limit int) ([]SearchItem, error)
}

type LinkGraph interface {
	Link(sourceType, sourceID, targetType, targetID string) error
	LinkWithRelation(sourceType, sourceID, targetType, targetID, relation string) error
	GetLinks(entityType, entityID string) ([]SearchItem, error)
}
