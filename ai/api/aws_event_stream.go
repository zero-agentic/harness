package api

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"iter"
)

// awsMessage is one message of AWS's event stream: what its headers say it
// is, and its payload.
type awsMessage struct {
	// Type is "event", "exception" or "error".
	Type string
	// Name is the event's type, the exception's, or the error's code.
	Name    string
	Payload []byte
	// Error is an error's message.
	Error string
}

// maxAWSMessage is the most bytes a message of the stream may have.
const maxAWSMessage = 24 << 20

var errAWSMessage = errors.New("the API's stream has a broken message")

// awsMessages reads the messages of AWS's event stream
// (application/vnd.amazon.eventstream) from r: each the lengths of the
// message and of its headers with their checksum, the headers, the payload,
// and the checksum of it all. A read error, or a message that is broken or
// cut off, ends the sequence with an error.
func awsMessages(r io.Reader) iter.Seq2[awsMessage, error] {
	return func(yield func(awsMessage, error) bool) {
		for {
			m, err := readAWSMessage(r)
			if errors.Is(err, io.EOF) {
				return
			}
			if !yield(m, err) || err != nil {
				return
			}
		}
	}
}

// readAWSMessage reads one message; io.EOF is the end of the stream.
func readAWSMessage(r io.Reader) (awsMessage, error) {
	var prelude [12]byte
	if _, err := io.ReadFull(r, prelude[:]); err != nil {
		return awsMessage{}, cutOff(err)
	}
	total, headers := binary.BigEndian.Uint32(prelude[:4]), binary.BigEndian.Uint32(prelude[4:8])
	if crc32.ChecksumIEEE(prelude[:8]) != binary.BigEndian.Uint32(prelude[8:]) || total > maxAWSMessage || uint64(total) < uint64(headers)+16 {
		return awsMessage{}, errAWSMessage
	}
	rest := make([]byte, total-12)
	if _, err := io.ReadFull(r, rest); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return awsMessage{}, cutOff(err)
	}
	end := len(rest) - 4
	if crc32.Update(crc32.ChecksumIEEE(prelude[:]), crc32.IEEETable, rest[:end]) != binary.BigEndian.Uint32(rest[end:]) {
		return awsMessage{}, errAWSMessage
	}
	m := awsMessage{Payload: rest[headers:end]}
	return m, m.readHeaders(rest[:headers])
}

// cutOff is err, with a stream that ends within a message as a broken one.
func cutOff(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return errAWSMessage
	}
	return err
}

// awsHeaderSizes are the sizes of the values of a header, by their type;
// types 6 and 7, bytes and a string, say theirs before the value.
var awsHeaderSizes = [...]int{0: 0, 1: 0, 2: 1, 3: 2, 4: 4, 5: 8, 8: 8, 9: 16}

func (m *awsMessage) readHeaders(b []byte) error {
	for len(b) > 0 {
		n := int(b[0])
		if len(b) < n+2 {
			return errAWSMessage
		}
		name, kind := string(b[1:n+1]), int(b[n+1])
		b = b[n+2:]
		size := 0
		switch {
		case kind == 6 || kind == 7:
			if len(b) < 2 {
				return errAWSMessage
			}
			size = int(binary.BigEndian.Uint16(b))
			b = b[2:]
		case kind < len(awsHeaderSizes):
			size = awsHeaderSizes[kind]
		default:
			return errAWSMessage
		}
		if len(b) < size {
			return errAWSMessage
		}
		value := string(b[:size])
		b = b[size:]
		switch name {
		case ":message-type":
			m.Type = value
		case ":event-type", ":exception-type", ":error-code":
			m.Name = value
		case ":error-message":
			m.Error = value
		}
	}
	return nil
}
