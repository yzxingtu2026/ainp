package aimodel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type imageCatalogModel struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Architecture struct {
		Input  []string `json:"input_modalities"`
		Output []string `json:"output_modalities"`
	} `json:"architecture"`
	Parameters map[string]ImageParameter `json:"supported_parameters"`
}

func imageModelsURL(base string) string {
	base = strings.TrimRight(base, "/")
	if base == "" {
		base = "https://openrouter.ai/api/v1"
	}
	return base + "/images/models"
}

func (a *HTTPDiscoveryAdapter) fetchOpenRouterImages(ctx context.Context, base, key string) ([]imageCatalogModel, error) {
	address := imageModelsURL(base)
	if _, err := SafeEndpoint(address); err != nil {
		return nil, err
	}
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, address, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid image catalog endpoint")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := a.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("image catalog request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image catalog returned status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxDiscoveryBody+1))
	if err != nil || len(body) > MaxDiscoveryBody {
		return nil, fmt.Errorf("image catalog response exceeds size limit")
	}
	var page struct {
		Data []imageCatalogModel `json:"data"`
	}
	if json.Unmarshal(body, &page) != nil || len(page.Data) > 1000 {
		return nil, fmt.Errorf("invalid image catalog response")
	}
	return page.Data, nil
}

func (a *HTTPDiscoveryAdapter) openRouterImageCatalog(ctx context.Context) []imageCatalogModel {
	a.catalogMu.Lock()
	defer a.catalogMu.Unlock()
	if time.Since(a.imageCatalogAt) < 5*time.Minute {
		return a.imageCatalog
	}
	a.imageCatalogAt = time.Now()
	models, err := a.fetchOpenRouterImages(ctx, "", "")
	if err == nil {
		a.imageCatalog = models
	}
	return a.imageCatalog
}

func selectOpenRouterImage(id string, families []string, models []imageCatalogModel) (imageCatalogModel, bool) {
	for _, model := range models {
		if strings.EqualFold(model.ID, id) {
			return model, true
		}
	}
	var candidates []imageCatalogModel
	for _, model := range models {
		if modelSuffix(model.ID) == modelSuffix(id) {
			candidates = append(candidates, model)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], true
	}
	for _, family := range families {
		var match imageCatalogModel
		count := 0
		for _, model := range candidates {
			if strings.EqualFold(strings.Split(model.ID, "/")[0], family) {
				match, count = model, count+1
			}
		}
		if count == 1 {
			return match, true
		}
		if count > 1 {
			return imageCatalogModel{}, false
		}
	}
	return imageCatalogModel{}, false
}

func fromOpenRouterImage(id string, model imageCatalogModel) RemoteModel {
	capabilities := baseCapabilities(ModelTypeImage)
	if len(model.Architecture.Input) > 0 {
		capabilities.InputModalities = nil
		for _, modality := range model.Architecture.Input {
			addModality(&capabilities.InputModalities, modality)
		}
	}
	if len(model.Architecture.Output) > 0 {
		capabilities.OutputModalities = nil
		for _, modality := range model.Architecture.Output {
			addModality(&capabilities.OutputModalities, modality)
		}
	}
	parameters := make(map[string]ImageParameter)
	for _, key := range []string{"resolution", "aspect_ratio", "n", "input_references", "output_format"} {
		if p, ok := model.Parameters[key]; ok {
			parameters[key] = p
		}
	}
	limits := Limits{ImageParameters: parameters}
	if p, ok := parameters["input_references"]; ok && p.Max != nil {
		limits.MaxInputImages = *p.Max
	}
	name := strings.TrimSpace(model.Name)
	if name == "" {
		name = id
	}
	confirmed := len(parameters) > 0 && contains(capabilities.OutputModalities, []Modality{ModalityImage}) && limits.Validate() == nil
	return RemoteModel{ID: id, DisplayName: name, SuggestedType: ModelTypeImage, SuggestedCapabilities: capabilities, SuggestedLimits: limits, MetadataSource: MetadataOpenRouter, MetadataConfirmed: confirmed}
}

func (a *HTTPDiscoveryAdapter) discoverOpenRouterImages(ctx context.Context, in DiscoveryRequest) (RemoteModelPage, error) {
	models, err := a.fetchOpenRouterImages(ctx, in.BaseURL, in.APIKey)
	if err != nil {
		return RemoteModelPage{}, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	start := 0
	if in.Cursor != "" {
		found := false
		for i, model := range models {
			if model.ID == in.Cursor {
				start, found = i+1, true
				break
			}
		}
		if !found {
			return RemoteModelPage{}, fmt.Errorf("invalid image catalog cursor")
		}
	}
	page := RemoteModelPage{Items: make([]RemoteModel, 0, limit)}
	for i := start; i < len(models) && len(page.Items) < limit; i++ {
		model := fromOpenRouterImage(models[i].ID, models[i])
		if !model.MetadataConfirmed {
			model = resolveCatalogModel(models[i].ID, ProtocolOpenRouterImage, in.ProviderCode, in.BaseURL, nil, liteLLMSnapshot())
			// A LiteLLM mode alone cannot authorize Image API parameters.
			// Keep the suggestion, but route it through the manual editor.
			if len(model.SuggestedLimits.ImageParameters) == 0 {
				model.MetadataSource = ""
				model.MetadataConfirmed = false
			}
		}
		page.Items = append(page.Items, model)
	}
	if start+len(page.Items) < len(models) {
		page.NextCursor = models[start+len(page.Items)-1].ID
	}
	return page, nil
}
