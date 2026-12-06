package handoff

type Actuators struct {
	Units []Actuator `json:"units"`
}

type Actuator struct {
	Unit      string `json:"unit"`
	Path      string `json:"path"`
	Account   string `json:"account"`
	ExecStart string `json:"exec_start"`
}

func (s *Service) actuatorsSection() Actuators {
	units := make([]Actuator, 0, len(s.emitted.Units))
	for _, unit := range s.emitted.Units {
		units = append(units, Actuator{
			Unit:      unit.Unit,
			Path:      unit.Path,
			Account:   unit.Account,
			ExecStart: unit.ExecStart,
		})
	}
	return Actuators{Units: units}
}
