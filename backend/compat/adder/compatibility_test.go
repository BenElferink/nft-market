// The executable ingestion bridge keeps this isolated Adder graph separate from
// the backend. These fixtures freeze its native bytes and lossy event boundary.
package addercompat_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/blinklabs-io/adder/event"
	_ "github.com/blinklabs-io/adder/input/utxorpc"
	"github.com/blinklabs-io/gouroboros/ledger"
)

func TestPinnedNativeBlockAndLossyEventBoundary(t *testing.T) {
	raw, err := os.ReadFile("../../internal/evidence/testdata/conway_block.hex")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	block, err := ledger.NewBlockFromCbor(ledger.BlockTypeConway, wire)
	if err != nil {
		t.Fatal(err)
	}
	b := event.NewBlockEvent(block, true)
	if b.BlockHash != "27807a70215e3e018eec9be8c619c692e06a78ebcb63daf90d7abe823f3bbf47" || !bytes.Equal(b.BlockCbor, wire) {
		t.Fatal("native block evidence changed")
	}
	if len(block.Transactions()) == 0 {
		t.Fatal("fixture lost transactions")
	}
	for _, tx := range block.Transactions() {
		e := event.NewTransactionEvent(block, tx, true, nil)
		// JSON intentionally omits the authenticated ledger/witness objects. This
		// freezes why consumers require block bytes rather than event JSON archives.
		if e.Transaction == nil || e.Witnesses == nil {
			t.Fatal("decoded evidence missing")
		}
		encoded, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err = json.Unmarshal(encoded, &fields); err != nil {
			t.Fatal(err)
		}
		if _, present := fields["witnesses"]; present {
			t.Fatal("reassess pinned JSON loss boundary")
		}
		if _, present := fields["Transaction"]; present {
			t.Fatal("reassess pinned JSON loss boundary")
		}
	}
}
