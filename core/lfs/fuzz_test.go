package lfs

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

// frame writes one text packet the way a client does, so the seeds below are the
// shapes a real pusher sends rather than plausible-looking bytes.
func frame(payload string) string {
	return fmt.Sprintf("%04x%s", len(payload)+4, payload)
}

// FuzzPktReader drives the reader that turns a stream from a pusher into packet
// lengths and payloads. A length that is believed when it should not be is how a
// stream parser is turned into an allocation or a desynchronised connection.
//
// Properties:
//
//   - It cannot return more bytes than it was given, so no packet invents data.
//   - A control packet carries no payload.
//   - What it reads survives being written again. The two sides of this protocol
//     are this same file, and a round trip that disagrees means a client and the
//     server would disagree about where a packet ends.
func FuzzPktReader(f *testing.F) {
	for _, seed := range []string{
		frame("version https://git-lfs/1.0\n") + "0000",
		frame("batch\n") + "0001" + frame("upload\n") + "0000",
		frame("put\n") + "0001" + frame("123\n") + "0000",
		frame("a") + frame("b") + "0000",
		"",
		"0000",
		"0001",
		"0002",
		"0003",
		"0004",
		"0005a",
		"zzzz",
		"FFFF",
		"ffff",
		"ffffshort",
		"0005a0000",
		frame("x\n") + "0001" + "0000",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, stream string) {
		pr := newPktReader(strings.NewReader(stream))
		var lines []string
		read := 0
		for {
			data, kind, err := pr.next()
			if err != nil {
				// Either the input ended between packets or it was refused.
				break
			}
			if kind != -1 {
				if data != nil {
					t.Fatalf("control packet %d carried %d bytes", kind, len(data))
				}
				continue
			}
			read += len(data)
			lines = append(lines, strings.TrimRight(string(data), "\n"))
		}
		if read > len(stream) {
			t.Fatalf("read %d bytes of payload from a %d byte stream", read, len(stream))
		}
		if len(lines) == 0 {
			return
		}
		// Write the lines back out and read them again. pkt appends the newline the
		// framing counts, which is why the comparison is on the trimmed line.
		var buf bytes.Buffer
		pw := newPktWriter(&buf)
		for _, line := range lines {
			if err := pw.pkt(line); err != nil {
				// An oversized line cannot be written back; the reader refuses it too.
				return
			}
		}
		if err := pw.flush(); err != nil {
			t.Fatalf("flush: %v", err)
		}
		again := newPktReader(bytes.NewReader(buf.Bytes()))
		for i, want := range lines {
			data, kind, err := again.next()
			if err != nil || kind != -1 {
				t.Fatalf("line %d (%q) did not survive re-encoding: kind %d, err %v", i, want, kind, err)
			}
			if got := strings.TrimRight(string(data), "\n"); got != want {
				t.Fatalf("line %d re-encoded as %q, want %q", i, got, want)
			}
		}
	})
}

// FuzzReadBatch drives the two loops above the packet reader: the arguments up to
// a delimiter, then the object lines up to a flush. These are the loops that a
// stream can hold open, so the property is that each one terminates on the input
// it was given and returns no more than it contains.
func FuzzReadBatch(f *testing.F) {
	for _, seed := range []string{
		frame("batch\n") + "0001" + frame("upload\n") + frame("oid size\n") + "0000",
		frame("batch\n") + "0000",
		"0001" + "0000",
		"0001",
		frame("a\n") + "0001" + frame("b\n") + frame("c\n") + "0000",
		"",
		"0000",
		"zzzz",
		"0005a" + "0000",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, stream string) {
		args, lines, err := newPktReader(strings.NewReader(stream)).readBatch()
		if err != nil {
			return
		}
		returned := 0
		for _, list := range [][]string{args, lines} {
			for _, line := range list {
				returned += len(line)
				if strings.HasSuffix(line, "\n") {
					t.Fatalf("readBatch returned %q with its newline still attached", line)
				}
			}
		}
		if returned > len(stream) {
			t.Fatalf("readBatch returned %d bytes from a %d byte stream", returned, len(stream))
		}
	})
}
