package indexer

import "errors"

type chainProgress struct {
	Height, Slot int64
	Hash         string
	boundary     bool
}

func (p *chainProgress) accept(b Block) error {
	if p.Hash != "" && b.Ancestor != p.Hash {
		return errors.New("chain ancestor gap")
	}
	if b.EpochBoundary {
		if p.boundary || (p.Height < 0 && b.Height != 0) || (p.Height >= 0 && b.Height != p.Height) {
			return errors.New("chain boundary height gap")
		}
		p.Height, p.Hash, p.boundary = b.Height, b.Hash, true
		return nil
	}
	if b.Height != p.Height+1 || b.Slot < p.Slot {
		return errors.New("chain height or slot gap")
	}
	p.Height, p.Slot, p.Hash, p.boundary = b.Height, b.Slot, b.Hash, false
	return nil
}
