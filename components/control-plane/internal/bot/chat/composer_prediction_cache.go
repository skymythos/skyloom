package workspaceagent

import "time"

// acquire 不等待其他推理，避免重复调用及无界排队。
func (p *composerPredictions) acquire(key predictionKey, fingerprint [32]byte) (string, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if entry, ok := p.cache[key]; ok {
		if now.Before(entry.expires) && entry.context == fingerprint {
			return entry.text, true, nil
		}
		delete(p.cache, key)
	}
	if p.inflight[key] || len(p.inflight) >= 8 {
		return "", false, ErrSidecarCapacity
	}
	p.inflight[key] = true
	return "", false, nil
}

func (p *composerPredictions) release(key predictionKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.inflight, key)
}

const predictionCacheTTL = 24 * time.Hour

func (p *composerPredictions) store(key predictionKey, fingerprint [32]byte, text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if len(p.cache) >= 256 {
		var oldest predictionKey
		var expiry time.Time
		for k, entry := range p.cache {
			if expiry.IsZero() || entry.expires.Before(expiry) {
				oldest, expiry = k, entry.expires
			}
		}
		delete(p.cache, oldest)
	}
	p.cache[key] = predictionEntry{text: text, context: fingerprint, expires: now.Add(predictionCacheTTL)}
}
