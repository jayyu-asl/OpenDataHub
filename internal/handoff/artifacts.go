package handoff

import (
	"context"

	"github.com/jayyu-asl/OpenDataHub/internal/delivery"
	"github.com/jayyu-asl/OpenDataHub/internal/distribution"
	"github.com/jayyu-asl/OpenDataHub/internal/inventory"
)

const StateRecorded = "recorded"

type Artifacts struct {
	Distribution    string           `json:"distribution"`
	Version         string           `json:"version"`
	MediaRevision   string           `json:"media_revision"`
	PayloadRoot     string           `json:"payload_root"`
	TrustedKeys     []string         `json:"trusted_keys"`
	Pinned          []PinnedArtifact `json:"pinned"`
	PlacedDocuments []PlacedDocument `json:"placed_documents"`
	Hosts           []HostRuntime    `json:"hosts"`
}

type PinnedArtifact struct {
	ID          string                  `json:"id"`
	Kind        string                  `json:"kind"`
	Version     string                  `json:"version"`
	Identity    string                  `json:"identity"`
	PayloadRoot string                  `json:"payload_root"`
	Evidence    []distribution.Evidence `json:"evidence"`
}

type PlacedDocument struct {
	ID     string `json:"id"`
	Digest string `json:"digest"`
}

type HostRuntime struct {
	Host     string                 `json:"host"`
	State    string                 `json:"state"`
	Bundles  []delivery.BundleState `json:"bundles"`
	Boundary delivery.Boundary      `json:"boundary"`
}

func (s *Service) artifactsSection(ctx context.Context, cluster string, hosts []inventory.Host) (Artifacts, error) {
	section := Artifacts{
		Distribution:    s.pinned.Distribution.ID,
		Version:         s.pinned.Distribution.Version,
		MediaRevision:   s.pinned.MediaRevision,
		PayloadRoot:     s.pinned.PayloadRoot,
		TrustedKeys:     distribution.PinnedTrust().KeyIDs(),
		Pinned:          s.pinnedArtifacts(),
		PlacedDocuments: s.placedDocuments(),
		Hosts:           []HostRuntime{},
	}

	for _, host := range hosts {
		runtime := HostRuntime{Host: host.DNSName, State: StateNotRecorded, Bundles: []delivery.BundleState{}}
		if s.delivery != nil {
			report, err := s.delivery.Report(ctx, cluster, host.HostID)
			if err != nil {
				return Artifacts{}, err
			}
			runtime.State = StateRecorded
			runtime.Bundles = report.Bundles
			runtime.Boundary = report.Boundary
		}
		section.Hosts = append(section.Hosts, runtime)
	}
	return section, nil
}

func (s *Service) pinnedArtifacts() []PinnedArtifact {
	pinned := make([]PinnedArtifact, 0, len(s.pinned.Artifacts))
	for _, artifact := range s.pinned.Artifacts {
		reference, err := s.pinned.Resolve(artifact.ID)
		if err != nil {
			continue
		}
		evidence := artifact.Evidence
		if evidence == nil {
			evidence = []distribution.Evidence{}
		}
		pinned = append(pinned, PinnedArtifact{
			ID:          reference.ID,
			Kind:        reference.Kind,
			Version:     reference.Version,
			Identity:    reference.Identity,
			PayloadRoot: reference.PayloadRoot,
			Evidence:    evidence,
		})
	}
	return pinned
}

func (s *Service) placedDocuments() []PlacedDocument {
	documents := make([]PlacedDocument, 0, len(s.pinned.PlacedDocuments))
	for _, document := range s.pinned.PlacedDocuments {
		documents = append(documents, PlacedDocument{ID: document.ID, Digest: document.Digest})
	}
	return documents
}
