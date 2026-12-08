package distribution

import "github.com/jayyu-asl/OpenDataHub/internal/definition"

func (m Manifest) Definition(id string) (definition.Pin, bool) {
	for _, pin := range m.Definitions {
		if pin.ID == id {
			return pin, true
		}
	}
	return definition.Pin{}, false
}

func (m Manifest) DefinitionPins() []definition.Pin {
	return m.Definitions
}

func (m Manifest) VerifyDocument(id string, content []byte) error {
	return m.VerifyDocuments([]PlacedDocument{{ID: id, Content: content}})
}
