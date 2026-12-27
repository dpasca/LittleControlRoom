package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestOwnerBoardReceiptMessageLookup(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "receipts.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	_, err = st.db.ExecContext(ctx, `
		INSERT INTO board_watches(id,board_id,project_path,provider,target_session_id,outbox_path,state,created_at,updated_at)
		VALUES ('w','b','/demo','codex','s','outbox','active',1,1);
		INSERT INTO board_watch_events(watch_id,event_id,item_id,event_created_at,ingested_at,state,message_id)
		VALUES ('w','missing','one',1,1,'queued','saved'),('w','unlinked','two',2,2,'queued','');
		INSERT INTO engineer_messages(id,operation_id,project_path,provider,prompt,state,created_at,updated_at)
		VALUES ('found','board-review:w:unlinked','/demo','codex','review','delivered',2,2),
		       ('unrelated','','/demo','codex','other','queued',1,1)`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := st.ListOwnerBoardReceipts(ctx, "/demo", "b")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].MessageID != "found" || got[0].MessageState != "delivered" ||
		got[1].MessageID != "saved" || got[1].MessageState != "" {
		t.Fatalf("receipts with unlinked and missing messages: %+v", got)
	}

	// A scan here rereads the entire mailbox for every candidate receipt.
	rows, err := st.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+boardWatchEventStatusQuery(ownerBoardReceiptSelection), "/demo", "b")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	var indexed bool
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
		if strings.HasPrefix(detail, "SEARCH ") && strings.Contains(detail, "idx_engineer_messages_operation") {
			indexed = true
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !indexed {
		t.Fatalf("expected indexed operation lookup, got %v", plan)
	}
}
