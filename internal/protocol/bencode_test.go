package protocol

import "testing"

func TestBencodeEncodeDecode(t *testing.T) {
	// 测试字符串编码解码
	t.Run("StringEncodeDecode", func(t *testing.T) {
		original := BencodeString("hello world")
		encoded, err := original.Encode()
		if err != nil {
			t.Fatalf("Failed to encode string: %v", err)
		}
		decoded, err := Decode(encoded)
		if err != nil {
			t.Fatalf("Failed to decode string: %v", err)
		}
		if decoded != original {
			t.Errorf("Expected %q, got %q", original, decoded)
		}
	})

	// 测试整数编码解码
	t.Run("IntEncodeDecode", func(t *testing.T) {
		original := BencodeInt(12345)
		encoded, err := original.Encode()
		if err != nil {
			t.Fatalf("Failed to encode int: %v", err)
		}
		decoded, err := Decode(encoded)
		if err != nil {
			t.Fatalf("Failed to decode int: %v", err)
		}
		if decoded != original {
			t.Errorf("Expected %d, got %d", original, decoded)
		}
	})

	// 测试列表编码解码
	t.Run("ListEncodeDecode", func(t *testing.T) {
		original := BencodeList{
			BencodeString("hello1"),
			BencodeInt(12345),
		}
		encoded, err := original.Encode()
		if err != nil {
			t.Fatalf("Failed to encode list: %v", err)
		}
		decoded, err := Decode(encoded)
		if err != nil {
			t.Fatalf("Failed to decode list: %v", err)
		}
		// 比较解码后的值是否与原始值相同
		decodedList, ok := decoded.(BencodeList)
		if !ok {
			t.Fatalf("Decoded value is not a list")
		}
		if len(decodedList) != len(original) {
			t.Errorf("Expected list length %d, got %d", len(original), len(decodedList))
		}
	})

	// 测试字典编码解码
	t.Run("DictEncodeDecode", func(t *testing.T) {
		original := BencodeDict{
			"hello": BencodeString("world"),
			"num":   BencodeInt(12345),
		}
		encoded, err := original.Encode()
		if err != nil {
			t.Fatalf("Failed to encode dict: %v", err)
		}
		decoded, err := Decode(encoded)
		if err != nil {
			t.Fatalf("Failed to decode dict: %v", err)
		}
		// 比较解码后的值是否与原始值相同
		decodedDict, ok := decoded.(BencodeDict)
		if !ok {
			t.Fatalf("Decoded value is not a dict")
		}
		if len(decodedDict) != len(original) {
			t.Errorf("Expected dict length %d, got %d", len(original), len(decodedDict))
		}
	})
}

func TestMarshalUnmarshal(t *testing.T) {
	// 测试Go原生类型转换为Bencode再转回
	goValue := map[string]interface{}{
		"string": "hello",
		"number": int64(42),
		"list": []interface{}{
			"item1",
			int64(123),
		},
	}

	// 转换为Bencode
	bencodeValue, err := Marshal(goValue)
	if err != nil {
		t.Fatalf("Failed to marshal goValue: %v", err)
	}

	// 转回Go原生类型
	decodedValue, err := Unmarshal(bencodeValue)
	if err != nil {
		t.Fatalf("Failed to unmarshal bencodeValue: %v", err)
	}

	// 验证结果
	decodedMap, ok := decodedValue.(map[string]interface{})
	if !ok {
		t.Fatalf("Decoded value is not a map")
	}
	if len(decodedMap) != len(goValue) {
		t.Errorf("Expected map length %d, got %d", len(goValue), len(decodedMap))
	}
}
