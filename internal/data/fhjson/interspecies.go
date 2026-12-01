package fhjson

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"

	"github.com/playbymail/fh/internal/model"
)

// The interspecies transactions and the texts of the messages species send
// each other, in the files fhc keeps them in: interspecies.dat, an array of
// fixed-size records, and one m<number>.msg file per message, named for the
// number its MessageToSpecies transaction carries.

// transactionSize is the size of one interspecies.dat record:
//
//	offset   0: int32 type
//	offset   4: int16 donor
//	offset   6: int16 recipient
//	offset   8: int32 value
//	offset  12: uint8 x, y, z, pn
//	offset  16: int32 number1
//	offset  20: name1[40]
//	offset  60: int32 number2
//	offset  64: name2[40]
//	offset 104: int32 number3
//	offset 108: name3[40]
//
// fhc: transactionio.go.
const transactionSize = 148

// nameSize is the size of a name field; a name keeps at most nameSize-1
// bytes and a terminating NUL.
const nameSize = 40

// ReadTransactions reads dir's interspecies.dat. A missing file holds no
// transactions.
func ReadTransactions(dir string) ([]model.Transaction, error) {
	b, err := os.ReadFile(filepath.Join(dir, "interspecies.dat"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(b)%transactionSize != 0 {
		return nil, fmt.Errorf("interspecies.dat: %d bytes is not a whole number of %d-byte records", len(b), transactionSize)
	}
	i32 := func(r []byte) int { return int(int32(binary.LittleEndian.Uint32(r))) }
	i16 := func(r []byte) int { return int(int16(binary.LittleEndian.Uint16(r))) }
	name := func(r []byte) string {
		r = r[:nameSize]
		if i := bytes.IndexByte(r, 0); i >= 0 {
			r = r[:i]
		}
		return string(r)
	}
	var out []model.Transaction
	for ; len(b) > 0; b = b[transactionSize:] {
		out = append(out, model.Transaction{
			Type: i32(b[0:]), Donor: i16(b[4:]), Recipient: i16(b[6:]), Value: i32(b[8:]),
			X: int(b[12]), Y: int(b[13]), Z: int(b[14]), PN: int(b[15]),
			Number1: i32(b[16:]), Name1: name(b[20:]),
			Number2: i32(b[60:]), Name2: name(b[64:]),
			Number3: i32(b[104:]), Name3: name(b[108:]),
		})
	}
	return out, nil
}

// WriteTransactions writes ts to dir's interspecies.dat, or removes the
// file when there are none. Coordinates keep their low byte and names their
// first 39 bytes, as in fhc's file.
func WriteTransactions(dir string, ts []model.Transaction) error {
	path := filepath.Join(dir, "interspecies.dat")
	if len(ts) == 0 {
		_ = os.Remove(path)
		return nil
	}
	buf := make([]byte, len(ts)*transactionSize)
	for i, t := range ts {
		r := buf[i*transactionSize:]
		binary.LittleEndian.PutUint32(r[0:], uint32(int32(t.Type)))
		binary.LittleEndian.PutUint16(r[4:], uint16(int16(t.Donor)))
		binary.LittleEndian.PutUint16(r[6:], uint16(int16(t.Recipient)))
		binary.LittleEndian.PutUint32(r[8:], uint32(int32(t.Value)))
		r[12], r[13], r[14], r[15] = byte(t.X), byte(t.Y), byte(t.Z), byte(t.PN)
		binary.LittleEndian.PutUint32(r[16:], uint32(int32(t.Number1)))
		binary.LittleEndian.PutUint32(r[60:], uint32(int32(t.Number2)))
		binary.LittleEndian.PutUint32(r[104:], uint32(int32(t.Number3)))
		copy(r[20:20+nameSize-1], t.Name1)
		copy(r[64:64+nameSize-1], t.Name2)
		copy(r[108:108+nameSize-1], t.Name3)
	}
	return os.WriteFile(path, buf, 0o644)
}

// messageFile matches a message file's name and captures its number.
var messageFile = regexp.MustCompile(`^m(\d+)\.msg$`)

// ReadMessages reads dir's message files, keyed by message number. It
// returns nil when there are none.
func ReadMessages(dir string) (map[int]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out map[int]string
	for _, e := range entries {
		m := messageFile.FindStringSubmatch(e.Name())
		if m == nil || e.IsDir() {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		text, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = map[int]string{}
		}
		out[n] = string(text)
	}
	return out, nil
}

// WriteMessages writes one m<number>.msg file per message to dir and
// removes any other message file there.
func WriteMessages(dir string, msgs map[int]string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if m := messageFile.FindStringSubmatch(e.Name()); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				if _, keep := msgs[n]; keep && e.Name() == messageName(n) {
					continue
				}
			}
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	for n, text := range msgs {
		if err := os.WriteFile(filepath.Join(dir, messageName(n)), []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// messageName returns the file name of message n.
func messageName(n int) string { return fmt.Sprintf("m%d.msg", n) }
