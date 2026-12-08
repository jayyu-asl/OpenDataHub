package definition

type Pin struct {
	ID       string  `json:"id"`
	Major    int     `json:"major"`
	Adapter  Adapter `json:"adapter"`
	Document string  `json:"document"`
}

type Pinned interface {
	DefinitionPins() []Pin
	VerifyDocument(id string, content []byte) error
}
