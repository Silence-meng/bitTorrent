package protocol

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
)

// BencodeValue 表示可以被Bencode编码的值
type BencodeValue interface {
	Encode() ([]byte, error)
}

// BencodeString 表示Bencode中的字符串值
type BencodeString string

// BencodeInt 表示Bencode中的整数值
type BencodeInt int64

// BencodeList 表示Bencode中的列表值
type BencodeList []BencodeValue

// BencodeDict 表示Bencode中的字典值
type BencodeDict map[string]BencodeValue

// Encode 将BencodeString编码为字节数组
// s: 要编码的BencodeString
// 返回值: 编码后的字节数组和可能的错误
func (s BencodeString) Encode() ([]byte, error) {
	buf := bytes.Buffer{}
	buf.WriteString(fmt.Sprintf("%d:", len(s)))
	buf.WriteString(string(s))
	return buf.Bytes(), nil
}

// Encode 将BencodeInt编码为字节数组
// i: 要编码的BencodeInt
// 返回值: 编码后的字节数组和可能的错误
func (i BencodeInt) Encode() ([]byte, error) {
	return []byte(fmt.Sprintf("i%de", i)), nil
}

// Encode 将BencodeList编码为字节数组
// l: 要编码的BencodeList
// 返回值: 编码后的字节数组和可能的错误
func (l BencodeList) Encode() ([]byte, error) {
	buf := bytes.Buffer{}
	buf.WriteByte('l')
	for _, v := range l {
		b, err := v.Encode()
		if err != nil {
			return nil, err
		}
		buf.Write(b)
	}
	buf.WriteByte('e')
	return buf.Bytes(), nil
}

// Encode 将BencodeDict编码为字节数组
// d: 要编码的BencodeDict
// 返回值: 编码后的字节数组和可能的错误
func (d BencodeDict) Encode() ([]byte, error) {
	buf := bytes.Buffer{}
	buf.WriteByte('d')
	// Bencode字典要求按键排序
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b, err := d[k].Encode()
		if err != nil {
			return nil, err
		}
		buf.WriteString(fmt.Sprintf("%d:%s", len(k), k))
		buf.Write(b)
	}
	buf.WriteByte('e')
	return buf.Bytes(), nil
}

// Decode 将字节数组解码为BencodeValue
// data: 要解码的字节数组
// 返回值: 解码后的BencodeValue和可能的错误
func Decode(data []byte) (BencodeValue, error) {
	// 实现解码逻辑
	reader := bytes.NewReader(data)
	return decodeValue(reader)
}

// decodeValue 从Reader中解码BencodeValue
// r: 要解码的Reader
// 返回值: 解码后的BencodeValue和可能的错误
func decodeValue(reader *bytes.Reader) (BencodeValue, error) {
	// 实现解码逻辑
	// 读取第一个字节判断类型
	firstByte, err := reader.ReadByte()
	if err != nil {
		return nil, err
	}
	// 放回读取的第一个字节
	if err := reader.UnreadByte(); err != nil {
		return nil, err
	}
	switch firstByte {
	case 'i':
		return decodeInt(reader)
	case 'l':
		return decodeList(reader)
	case 'd':
		return decodeDict(reader)
	default:
		return decodeString(reader)
	}
}

// decodeString 从Reader中解码BencodeString
// r: 要解码的Reader
// 返回值: 解码后的BencodeString和可能的错误
func decodeString(r *bytes.Reader) (BencodeString, error) {
	// 读取字符串长度
	lengthStr := make([]byte, 0)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		if b == ':' {
			break
		}
		lengthStr = append(lengthStr, b)
	}
	// 解析长度
	length, err := strconv.ParseInt(string(lengthStr), 10, 64)
	if err != nil {
		return "", err
	}
	// 读取字符串内容
	strBytes := make([]byte, length)
	n, err := r.Read(strBytes)
	if err != nil {
		return "", err
	}
	if int64(n) < length {
		return "", io.ErrUnexpectedEOF
	}

	return BencodeString(strBytes), nil
}

// decodeInt 从Reader中解码BencodeInt
// r: 要解码的Reader
// 返回值: 解码后的BencodeInt和可能的错误
func decodeInt(r *bytes.Reader) (BencodeInt, error) {
	// 跳过'i'
	_, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	// 读取整数内容
	intStr := make([]byte, 0)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		if b == 'e' {
			break
		}
		if (b < '0' || b > '9') && b != '-' {
			return 0, fmt.Errorf("invalid int character: %c", b)
		}
		intStr = append(intStr, b)
	}
	// 解析整数
	i, err := strconv.ParseInt(string(intStr), 10, 64)
	if err != nil {
		return 0, err
	}
	return BencodeInt(i), nil
}

// decodeList 从Reader中解码BencodeList
// r: 要解码的Reader
// 返回值: 解码后的BencodeList和可能的错误
func decodeList(r *bytes.Reader) (BencodeList, error) {
	// 跳过'l'
	_, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	// 读取列表内容
	list := make(BencodeList, 0)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b == 'e' {
			break
		}
		// 放回读取的第一个字节
		if err := r.UnreadByte(); err != nil {
			return nil, err
		}
		v, err := decodeValue(r)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, nil
}

// decodeDict 从Reader中解码BencodeDict
// r: 要解码的Reader
// 返回值: 解码后的BencodeDict和可能的错误
func decodeDict(r *bytes.Reader) (BencodeDict, error) {
	// 跳过'd'
	_, err := r.ReadByte()
	if err != nil {
		return nil, err
	}
	// 读取字典内容
	dict := make(BencodeDict)
	for {
		b, err := r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil, errors.New("unexpected end of data while decoding dictionary")
			}
			return nil, err
		}
		if b == 'e' {
			break
		}
		// 放回读取的字节
		if err := r.UnreadByte(); err != nil {
			return nil, err
		}
		// 解码键（必须是字符串）
		k, err := decodeString(r)
		if err != nil {
			return nil, err
		}
		// 解码值
		v, err := decodeValue(r)
		if err != nil {
			return nil, err
		}
		dict[string(k)] = v
	}
	return dict, nil
}

// Marshal 将Go值编码为BencodeValue
// v: 要编码的Go值
// 返回值: 编码后的BencodeValue和可能的错误
func Marshal(v interface{}) (BencodeValue, error) {
	switch val := v.(type) {
	case string:
		return BencodeString(val), nil
	case int, int8, int16, int32, int64:
		// 使用类型断言和转换
		var num int64
		switch v.(type) {
		case int:
			num = int64(v.(int))
		case int8:
			num = int64(v.(int8))
		case int16:
			num = int64(v.(int16))
		case int32:
			num = int64(v.(int32))
		case int64:
			num = v.(int64)
		}
		return BencodeInt(num), nil
	case []interface{}:
		list := make(BencodeList, len(val))
		for i, item := range val {
			bval, err := Marshal(item)
			if err != nil {
				return nil, err
			}
			list[i] = bval
		}
		return list, nil
	case map[string]interface{}:
		dict := make(BencodeDict)
		for k, v := range val {
			bval, err := Marshal(v)
			if err != nil {
				return nil, err
			}
			dict[k] = bval
		}
		return dict, nil
	default:
		return nil, fmt.Errorf("unsupported type for bencode marshaling: %T", v)
	}
}

// Unmarshal 将BencodeValue解码为Go值
// bv: 要解码的BencodeValue
// 返回值: 解码后的Go值和可能的错误
func Unmarshal(bv BencodeValue) (interface{}, error) {
	switch val := bv.(type) {
	case BencodeString:
		return string(val), nil
	case BencodeInt:
		return int64(val), nil
	case BencodeList:
		list := make([]interface{}, len(val))
		for i, item := range val {
			v, err := Unmarshal(item)
			if err != nil {
				return nil, err
			}
			list[i] = v
		}
		return list, nil
	case BencodeDict:
		dict := make(map[string]interface{})
		for k, v := range val {
			v, err := Unmarshal(v)
			if err != nil {
				return nil, err
			}
			dict[k] = v
		}
		return dict, nil
	default:
		return nil, fmt.Errorf("unknown bencode value type: %T", val)
	}
}
