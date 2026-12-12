package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net/url"
	"regexp"
	"strings"
)

// Only ordinary HLS AES-128 with a playlist-provided identity key. Keep the
// key in memory for this one download. No DRM or license requests.
type hlsPart struct {
	raw, key string
	iv       [aes.BlockSize]byte
}
type playlistKey struct {
	raw      string
	explicit bool
	iv       [aes.BlockSize]byte
}

var keyAttribute = regexp.MustCompile(`^([A-Z0-9-]+)=("[^"]*"|[^,]+)(,|$)`)
var errHLSKey = errors.New("播放列表密钥格式不支持或密钥读取失败")

func parsePlaylistKey(base *url.URL, line string) (playlistKey, error) {
	var key playlistKey
	if line == "METHOD=NONE" {
		return key, nil
	}
	attrs := map[string]string{}
	for line != "" {
		a := keyAttribute.FindStringSubmatch(line)
		if a == nil {
			return key, errHLSKey
		}
		if _, exists := attrs[a[1]]; exists {
			return key, errHLSKey
		}
		attrs[a[1]] = strings.Trim(a[2], "\"")
		line = line[len(a[0]):]
	}
	if attrs["METHOD"] != "AES-128" || attrs["URI"] == "" || attrs["KEYFORMAT"] != "" && attrs["KEYFORMAT"] != "identity" {
		return key, errHLSKey
	}
	u, err := base.Parse(attrs["URI"])
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return key, errHLSKey
	}
	key.raw = u.String()
	if iv, found := attrs["IV"]; found {
		value, ok := strings.CutPrefix(strings.ToLower(iv), "0x")
		if !ok || value == "" || len(value) > 32 {
			return key, errHLSKey
		}
		if _, err := hex.Decode(key.iv[:], []byte(strings.Repeat("0", 32-len(value))+value)); err != nil {
			return key, errHLSKey
		}
		key.explicit = true
	}
	return key, nil
}
func (k playlistKey) part(raw string, sequence uint64) hlsPart {
	p := hlsPart{raw: raw, key: k.raw, iv: k.iv}
	if !k.explicit {
		binary.BigEndian.PutUint64(p.iv[8:], sequence)
	}
	return p
}

type partReader struct {
	keyURL string
	block  cipher.Block
}

func (p *partReader) prepare(ctx context.Context, fetch movieFetch, key string) error {
	if key == "" || key == p.keyURL {
		return nil
	}
	r, err := fetch(ctx, key)
	if err != nil {
		return errHLSKey
	}
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, 17))
	defer clear(b)
	if err != nil || r.StatusCode != 200 || len(b) != 16 {
		return errHLSKey
	}
	p.block, err = aes.NewCipher(b)
	if err == nil {
		p.keyURL = key
	}
	return err
}
func (p *partReader) copyPart(dst io.Writer, src io.Reader, part hlsPart) (int64, error) {
	if part.key != "" {
		const maxSegment = 32 << 20
		data, err := io.ReadAll(io.LimitReader(src, maxSegment+1))
		if err != nil || len(data) == 0 || len(data) > maxSegment || len(data)%aes.BlockSize != 0 || p.block == nil {
			return 0, errHLSKey
		}
		cipher.NewCBCDecrypter(p.block, part.iv[:]).CryptBlocks(data, data)
		padding := int(data[len(data)-1])
		if padding < 1 || padding > aes.BlockSize {
			return 0, errHLSKey
		}
		for _, v := range data[len(data)-padding:] {
			if int(v) != padding {
				return 0, errHLSKey
			}
		}
		src = bytes.NewReader(data[:len(data)-padding])
	}
	r := bufio.NewReader(src)
	header, _ := r.Peek(189)
	if len(header) < 189 || header[0] != 0x47 || header[188] != 0x47 {
		return 0, errors.New("非完整的 MPEG-TS 分片")
	}
	n, err := io.Copy(dst, r)
	if err != nil || n%188 != 0 {
		return n, errors.New("分片写入失败或不完整")
	}
	return n, nil
}
