package agentconversation

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
)

// 与 sessionjournal frame 格式保持一致；这里只做只读首帧探测，
// 目的是在组件执行任何恢复/截断写入前确认 owner。
const (
	journalFrameMagic      uint32 = 0x534A4E4C
	journalFrameVersion    uint16 = 1
	journalFrameHeaderSize        = 44
	journalFrameMaxPayload        = 16 << 20
)

var journalFrameCRC = crc32.MakeTable(crc32.Castagnoli)

// inspectJournalFirstFrame 只读解析第一条完整 frame。文件为空/不存在时 found=false。
// 解析失败必须 fail closed：调用方不能先让组件 recover（可能截断/同步）再检查 owner。
func inspectJournalFirstFrame(path string) (journalPayload, bool, error) {
	// #nosec G304 -- path 由 Store 的已校验 root 拼出，只读探测权威日志。
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return journalPayload{}, false, nil
	}
	if err != nil {
		return journalPayload{}, false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return journalPayload{}, false, err
	}
	if info.Size() == 0 {
		return journalPayload{}, false, nil
	}
	var header [journalFrameHeaderSize]byte
	if _, err = io.ReadFull(f, header[:]); err != nil {
		return journalPayload{}, false, fmt.Errorf("%w: journal header: %w", ErrUnavailable, err)
	}
	if err = validateJournalFrameHeader(header[:]); err != nil {
		return journalPayload{}, false, err
	}
	size := binary.BigEndian.Uint32(header[32:36])
	payload := make([]byte, size)
	if _, err = io.ReadFull(f, payload); err != nil {
		return journalPayload{}, false, fmt.Errorf("%w: journal payload: %w", ErrUnavailable, err)
	}
	if binary.BigEndian.Uint32(header[36:40]) != crc32.Checksum(payload, journalFrameCRC) {
		return journalPayload{}, false, fmt.Errorf("%w: journal payload checksum", ErrUnavailable)
	}
	var decoded journalPayload
	if err = json.Unmarshal(payload, &decoded); err != nil {
		return journalPayload{}, false, fmt.Errorf("%w: journal payload: %w", ErrUnavailable, err)
	}
	return decoded, true, nil
}

func validateJournalFrameHeader(header []byte) error {
	if binary.BigEndian.Uint32(header[0:4]) != journalFrameMagic {
		return fmt.Errorf("%w: journal frame magic", ErrUnavailable)
	}
	if binary.BigEndian.Uint16(header[4:6]) != journalFrameVersion {
		return fmt.Errorf("%w: journal frame version", ErrUnavailable)
	}
	if binary.BigEndian.Uint16(header[6:8]) != journalFrameHeaderSize {
		return fmt.Errorf("%w: journal frame header size", ErrUnavailable)
	}
	if binary.BigEndian.Uint64(header[8:16]) != 0 {
		return fmt.Errorf("%w: journal does not start at sequence 0", ErrUnavailable)
	}
	if binary.BigEndian.Uint32(header[28:32]) != 0 {
		return fmt.Errorf("%w: journal does not start at batch index 0", ErrUnavailable)
	}
	if size := binary.BigEndian.Uint32(header[32:36]); size > journalFrameMaxPayload {
		return fmt.Errorf("%w: journal first payload too large", ErrUnavailable)
	}
	if binary.BigEndian.Uint32(header[40:44]) != crc32.Checksum(header[:40], journalFrameCRC) {
		return fmt.Errorf("%w: journal header checksum", ErrUnavailable)
	}
	return nil
}

// preflightJournalOwner 在 sessionjournal.Open 之前只读校验权威日志 owner。
// 错误 owner 或无法识别的首帧不得触发恢复截断或 Rewrite。
func (s *Store) preflightJournalOwner() error {
	payload, found, err := inspectJournalFirstFrame(s.journalDataPath())
	if err != nil || !found {
		return err
	}
	if payload.Kind != "baseline" {
		return fmt.Errorf("%w: journal first frame kind %q", ErrUnavailable, payload.Kind)
	}
	if payload.Owner != s.owner {
		return ErrForbidden
	}
	return nil
}
