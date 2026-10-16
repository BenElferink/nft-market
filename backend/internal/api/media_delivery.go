package api

import "github.com/benelferink/nft-market/backend/internal/mediadelivery"

// enrichMedia walks only server-derived response documents, before the OpenAPI
// allowlist strips internal fields. Descriptors use only bounded immutable identities.
func (s *Server) enrichMedia(value any) any {
	builder := mediadelivery.Builder{Provider: s.Config.MediaDeliveryProvider, Gateways: s.Config.Public.MediaGateways}
	var walk func(any) any
	walk = func(value any) any {
		switch v := value.(type) {
		case map[string]any:
			if v == nil {
				return v
			}
			out := make(map[string]any, len(v)+4)
			for key, child := range v {
				out[key] = walk(child)
			}
			// A desk already has a latest mint result. Share it with its collection
			// instead of causing the browser to request the same lookup again.
			if latest, ok := v["latestMintImage"].(string); ok {
				if collection, ok := out["collection"].(map[string]any); ok && collection != nil {
					collection["latestMintImage"] = latest
					delete(collection, "latestMintImageDelivery")
					if delivery := builder.Describe(latest); delivery != nil {
						collection["latestMintImageDelivery"] = delivery
					}
				}
			}
			for _, key := range []string{"image", "logo", "banner", "latestMintImage", "collectionLogo"} {
				delete(out, key+"Delivery")
				if raw, ok := v[key].(string); ok {
					if delivery := builder.Describe(raw); delivery != nil {
						out[key+"Delivery"] = delivery
					}
				}
			}
			delete(out, "delivery")
			if raw, ok := v["src"].(string); ok {
				if delivery := builder.Describe(raw); delivery != nil {
					out["delivery"] = delivery
				}
			}
			return out
		case []map[string]any:
			if v == nil {
				return v
			}
			out := make([]any, len(v))
			for i, child := range v {
				out[i] = walk(child)
			}
			return out
		case []any:
			if v == nil {
				return v
			}
			out := make([]any, len(v))
			for i, child := range v {
				out[i] = walk(child)
			}
			return out
		default:
			return value
		}
	}
	return walk(value)
}
