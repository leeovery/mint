package notes

import (
	"context"
	"encoding/json"

	"mint/internal/config"
)

// MergeInputs is what a re-merge of a chunked run's part notes is composed from: the
// release's instructions without any one-time context, the Change Map, the commit text
// the run's calls carried, and every part's notes in chunk order.
type MergeInputs struct {
	head      preamble
	partNotes []string
}

type mergeInputsJSON struct {
	Instructions string   `json:"instructions"`
	ChangeMap    string   `json:"change_map"`
	CommitText   string   `json:"commit_text,omitempty"`
	PartNotes    []string `json:"part_notes"`
}

// MarshalJSON encodes in so a re-merge can be composed from it after a round trip.
func (in MergeInputs) MarshalJSON() ([]byte, error) {
	return json.Marshal(mergeInputsJSON{Instructions: in.head.instructions, ChangeMap: in.head.changeMap, CommitText: in.head.commitText, PartNotes: in.partNotes})
}

// UnmarshalJSON decodes merge inputs MarshalJSON encoded.
func (in *MergeInputs) UnmarshalJSON(data []byte) error {
	var doc mergeInputsJSON
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	*in = MergeInputs{head: preamble{instructions: doc.Instructions, changeMap: doc.ChangeMap, commitText: doc.CommitText}, partNotes: doc.PartNotes}
	return nil
}

// WithMergeInputs returns a copy of g that hands keep the merge inputs of each
// chunked run it writes; g itself is unchanged. A nil keep is handed nothing.
func (g *Generator) WithMergeInputs(keep func(MergeInputs)) *Generator {
	c := *g
	c.keepMergeInputs = keep
	return &c
}

// Remerge makes one merge call over in's part notes, with oneTimeContext appended to
// the instructions it carries, and returns its output byte-identical. A merge prompt
// over cfg.MaxPromptBytes is not sent and fails as ErrMergeTooLarge, as does a call
// whose failure is classified SIZE. A merge that returns reports Merged over the part
// notes it merged; the call's start reports nothing, as it never has.
func (g *Generator) Remerge(ctx context.Context, in MergeInputs, cfg config.Config, oneTimeContext string) (string, error) {
	head := in.head
	head.instructions = appendOneTimeContext(head.instructions, oneTimeContext)
	mergePrompt := composeMergePrompt(head, in.partNotes)
	if len(mergePrompt) > cfg.MaxPromptBytes {
		return "", ErrMergeTooLarge
	}
	body, err := g.sendMerge(ctx, mergePrompt, cfg.MaxPromptBytes)
	if err != nil {
		return "", err
	}
	g.progress.Merged(len(in.partNotes))
	return body, nil
}

// chunkedBody passes a chunked run's outcome on, handing keepMergeInputs the run's
// merge inputs once it is written; head's instructions are the release's, without the
// run's one-time context.
func (g *Generator) chunkedBody(head preamble, body string, partNotes []string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	if g.keepMergeInputs != nil {
		g.keepMergeInputs(MergeInputs{head: head, partNotes: partNotes})
	}
	return body, nil
}
