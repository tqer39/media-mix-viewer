package library

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/tqer39/media-mix-viewer/server/internal/metadata"
)

// DMMProposal is an offline draft, never accepted by the agent endpoint.
type DMMProposal struct {
	ProposalInput
	Source string
}

// DMMProposals models a provisional fixture contract only. The caller must
// independently verify the expected CID and floor; a work_fanza number alone
// does not establish either. No transport or persistence is attached.
func DMMProposals(raw []byte, cid, floor string, review ProposalReview, observed time.Time) []DMMProposal {
	type name struct {
		Name string `json:"name"`
	}
	var response struct {
		Result struct {
			Status int `json:"status"`
			Total  int `json:"total_count"`
			Items  []struct {
				CID   string `json:"content_id"`
				Floor string `json:"floor_code"`
				URL   string `json:"URL"`
				Info  struct {
					Author, Circle, Series, Publisher, Genre, Character, Content []name
				} `json:"iteminfo"`
			} `json:"items"`
		} `json:"result"`
	}
	if !review.SingleNumber || cid == "" || floor == "" || observed.IsZero() || json.Unmarshal(raw, &response) != nil {
		return nil
	}
	result := response.Result
	if result.Status != 200 || result.Total != 1 || len(result.Items) != 1 {
		return nil
	}
	item := result.Items[0]
	if item.CID != cid || item.Floor != floor || !validEvidence(item.URL) {
		return nil
	}
	info := item.Info
	var drafts []DMMProposal
	for _, role := range []struct {
		field  string
		values []name
	}{
		{"author", info.Author}, {"circle", info.Circle}, {"series", info.Series}, {"publisher", info.Publisher},
		{"genre", info.Genre}, {"character", info.Character}, {"content", info.Content},
	} {
		if !slices.Contains(review.Missing, role.field) {
			continue
		}
		for _, entry := range role.values {
			value := metadata.Clean(entry.Name)
			if value == "" || len([]rune(value)) > metadata.MaxName || (role.field == "content" && metadata.FanzaNumber(value) != "") {
				continue
			}
			drafts = append(drafts, DMMProposal{Source: "dmm", ProposalInput: ProposalInput{
				Field: role.field, Value: value, URL: item.URL, ObservedAt: observed.UTC(), Version: review.Version,
				Reason: fmt.Sprintf("CID %s とフロア %s が一致。iteminfo.%s に明記。", cid, floor, role.field),
			}})
			break
		}
	}
	return drafts
}
