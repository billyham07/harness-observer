package antigravity

import (
	"encoding/binary"
	"errors"
	"time"
)

// Minimal protobuf wire-format decoder for Antigravity SQLite blobs.
// Keeping this self-contained avoids pulling google.golang.org/protobuf into
// the dependency tree for a handful of verified wire tags.

const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

var errTruncatedProto = errors.New("truncated protobuf payload")

type protoField struct {
	num      uint64
	wireType uint64
	varint   uint64
	bytes    []byte
}

func decodeProtoFields(buf []byte) ([]protoField, error) {
	var out []protoField
	pos := 0
	for pos < len(buf) {
		tag, n := binary.Uvarint(buf[pos:])
		if n <= 0 {
			return out, errTruncatedProto
		}
		pos += n
		num := tag >> 3
		wt := tag & 7
		if num == 0 {
			return out, errors.New("invalid protobuf field number 0")
		}
		f := protoField{num: num, wireType: wt}
		switch wt {
		case wireVarint:
			v, vn := binary.Uvarint(buf[pos:])
			if vn <= 0 {
				return out, errTruncatedProto
			}
			pos += vn
			f.varint = v
		case wireFixed64:
			if pos+8 > len(buf) {
				return out, errTruncatedProto
			}
			f.varint = binary.LittleEndian.Uint64(buf[pos : pos+8])
			pos += 8
		case wireBytes:
			ln, lnN := binary.Uvarint(buf[pos:])
			if lnN <= 0 {
				return out, errTruncatedProto
			}
			pos += lnN
			if ln > uint64(len(buf)-pos) {
				return out, errTruncatedProto
			}
			f.bytes = buf[pos : pos+int(ln)]
			pos += int(ln)
		case wireFixed32:
			if pos+4 > len(buf) {
				return out, errTruncatedProto
			}
			f.varint = uint64(binary.LittleEndian.Uint32(buf[pos : pos+4]))
			pos += 4
		default:
			return out, errors.New("unsupported protobuf wire type")
		}
		out = append(out, f)
	}
	return out, nil
}

func decodePackedVarints(buf []byte) []int {
	var out []int
	pos := 0
	for pos < len(buf) {
		v, n := binary.Uvarint(buf[pos:])
		if n <= 0 {
			break
		}
		pos += n
		out = append(out, int(v))
	}
	return out
}

// decodeProtoTimestamp decodes google.protobuf.Timestamp (field 1 = seconds, field 2 = nanos).
func decodeProtoTimestamp(buf []byte) time.Time {
	fields, err := decodeProtoFields(buf)
	if err != nil {
		return time.Time{}
	}
	var sec, nanos int64
	for _, f := range fields {
		if f.wireType != wireVarint {
			continue
		}
		switch f.num {
		case 1:
			sec = int64(f.varint)
		case 2:
			nanos = int64(f.varint)
		}
	}
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, nanos).UTC()
}

func decodeStringPair(buf []byte) (string, string, bool) {
	fields, err := decodeProtoFields(buf)
	if err != nil {
		return "", "", false
	}
	var k, v string
	var hasK bool
	for _, f := range fields {
		if f.wireType != wireBytes {
			continue
		}
		switch f.num {
		case 1:
			k = string(f.bytes)
			hasK = true
		case 2:
			v = string(f.bytes)
		}
	}
	return k, v, hasK
}
