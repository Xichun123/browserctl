package wire

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"io"

	"github.com/Xichun123/browserctl/internal/contract"
)

const (
	RequestLimit  = 1024*1024 - 1
	ResponseLimit = 64*1024*1024 - 1
)

// NativeOrder matches Chrome Native Messaging's host byte order.
var NativeOrder binary.ByteOrder = binary.NativeEndian

func Encode(v any, limit int) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return EncodeBytes(body, limit)
}

func EncodeBytes(body []byte, limit int) ([]byte, error) {
	if len(body) == 0 || len(body) > limit {
		return nil, contract.NewFailure("TOO_LARGE", "消息超出连接限制", "请拆分命令或减少数据量")
	}
	out := make([]byte, 4+len(body))
	NativeOrder.PutUint32(out[:4], uint32(len(body)))
	copy(out[4:], body)
	return out, nil
}

func WriteFrame(w io.Writer, v any, limit int) error {
	pkt, err := Encode(v, limit)
	if err != nil {
		return err
	}
	_, err = w.Write(pkt)
	return err
}

func ReadFrame(r io.Reader, limit int) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := int(NativeOrder.Uint32(hdr[:]))
	if n <= 0 || n > limit {
		return nil, contract.NewFailure("BAD_FRAME", "消息长度无效", "检查本机连接与扩展版本")
	}
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func ReadJSON(r *bufio.Reader, limit int, out any) error {
	raw, err := ReadFrame(r, limit)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return contract.NewFailure("BAD_FRAME", "无效的本机响应", "检查本机连接与扩展版本")
	}
	return nil
}
