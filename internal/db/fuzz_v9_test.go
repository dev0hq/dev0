package db

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func FuzzDecryptBackupStreamV2(f *testing.F) {
	var validHdr [encStreamHeaderLen]byte
	copy(validHdr[:len(encStreamMagic)], encStreamMagic)
	binary.BigEndian.PutUint32(validHdr[encStreamHeaderLen-encStreamChunkFieldLen:], 1024)

	f.Add(validHdr[:], "secret")
	f.Add([]byte("DEV0ENC2short"), "secret")
	f.Add([]byte("DEV0ENC1invalid"), "secret")
	f.Add([]byte("NOTMAGIC12345678"), "secret")
	f.Add([]byte{}, "secret")
	f.Add(validHdr[:], "")

	f.Fuzz(func(t *testing.T, data []byte, passphrase string) {
		if len(data) > 4<<10 || len(passphrase) > 128 {
			return
		}
		_ = isStreamV2Bytes(data)
		if len(data) >= encStreamHeaderLen {
			prefix := data[len(encStreamMagic)+encBackupSaltLen : len(encStreamMagic)+encBackupSaltLen+encStreamNoncePrefixLen]
			nonce := buildStreamChunkNonce(prefix, 0)
			if len(nonce) != encBackupNonce {
				t.Fatalf("unexpected nonce len %d", len(nonce))
			}
			_ = buildStreamChunkAAD(data[:encStreamHeaderLen], 0, encStreamFlagFinal)
		}
		var out bytes.Buffer
		_, _ = DecryptBackupStream(bytes.NewReader(data), io.Discard, passphrase)
		_ = out
	})
}

func FuzzDiffExplainPlans(f *testing.F) {
	base := `{"engine":"postgres","totalCost":100,"totalTimeMs":5,"flat":[{"id":"1","op":"Index Scan","relation":"users","indexName":"idx_users_email","estimatedCost":10,"estimatedRows":1}]}`
	cand := `{"engine":"postgres","totalCost":500,"totalTimeMs":25,"flat":[{"id":"1","op":"Seq Scan","relation":"users","estimatedCost":450,"estimatedRows":10000}]}`
	f.Add(base, cand)
	f.Add(`{"engine":"sqlite","root":[{"id":"1","op":"SCAN","relation":"orders"}]}`, `{"engine":"sqlite","root":[{"id":"1","op":"SEARCH","relation":"orders","indexName":"idx_ord"}]}`)
	f.Add(`{}`, `{}`)
	f.Add(`not-json`, cand)
	f.Add(``, ``)

	f.Fuzz(func(t *testing.T, baseJSON, candJSON string) {
		if len(baseJSON) > 16<<10 || len(candJSON) > 16<<10 {
			return
		}
		var basePlan, candPlan ExplainPlanResult
		_ = json.Unmarshal([]byte(baseJSON), &basePlan)
		_ = json.Unmarshal([]byte(candJSON), &candPlan)
		diff := DiffExplainPlans(basePlan, candPlan)
		switch diff.Verdict {
		case "regression", "improved", "neutral":
		default:
			t.Fatalf("unexpected verdict %q", diff.Verdict)
		}
		if len(diff.NodeDiffs) > maxPlanDiffNodes {
			t.Fatalf("NodeDiffs len %d exceeded cap %d", len(diff.NodeDiffs), maxPlanDiffNodes)
		}
	})
}

func FuzzSQLLexerDialect(f *testing.F) {
	f.Add("sqlite", "SELECT [col]]name] FROM t WHERE x = 'it''s;fine' -- comment")
	f.Add("mysql", "/*!50000 SELECT `a``b` */ # hash\nSELECT 'esc\\'quote';")
	f.Add("mariadb", "DELIMITER //\nCREATE PROCEDURE p() BEGIN SELECT 1; END //\nDELIMITER ;")
	f.Add("postgres", "CREATE FUNCTION f() RETURNS void AS $fn$ BEGIN PERFORM 'a;b'; END; $fn$ LANGUAGE plpgsql;")
	f.Add("postgres", "SELECT E'escaped\\'quote', $$dollar;semi$$, 'plain\\';")
	f.Add("mssql", "SELECT [dbo].[users] FROM [db] /* unclosed")
	f.Add("", "")

	f.Fuzz(func(t *testing.T, engine, sqlText string) {
		if len(engine) > 64 || len(sqlText) > 8<<10 {
			return
		}
		dialect := NormalizeSQLDialect(engine)
		mode := sqlScanModeForDialect(dialect)
		tokens, _, _ := LexSQL(sqlText, mode)
		for _, tok := range tokens {
			if tok.Start < 0 || tok.End < tok.Start || tok.End > len(sqlText) {
				t.Fatalf("invalid token bounds [%d:%d] for len=%d", tok.Start, tok.End, len(sqlText))
			}
		}
		_ = checkBalancedParensWithLexer(sqlText, mode)
		_ = splitSQLStreamForDialect(bufio.NewReader(strings.NewReader(sqlText)), dialect, func(string) error { return nil })
	})
}
