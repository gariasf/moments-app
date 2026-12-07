package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"os"
	"strings"
)

func unknownFLACFrameSizes(file string) (failure error) {
	defer func() {
		if recover() != nil {
			failure = errors.New("the Moment's FLAC sample entry is cut short")
		}
	}()
	momentFile, failure := os.OpenFile(file, os.O_RDWR, 0)
	if failure != nil {
		return failure
	}
	defer momentFile.Close()
	header := make([]byte, 8)
	for offset := int64(0); ; {
		if _, failure := momentFile.ReadAt(header, offset); failure != nil {
			return failure
		}
		sizeBytes := int64(binary.BigEndian.Uint32(header))
		if string(header[4:]) != "moov" {
			offset += sizeBytes
			continue
		}
		moov := make([]byte, sizeBytes)
		if _, failure := momentFile.ReadAt(moov, offset); failure != nil {
			return failure
		}
		for _, trak := range mp4Boxes(moov[8:]) {
			if string(trak[4:8]) != "trak" {
				continue
			}
			stsd := trak[8:]
			for _, kind := range []string{"mdia", "minf", "stbl", "stsd"} {
				stsd = mp4Box(stsd, kind)
			}
			if entry := mp4Boxes(stsd[8:])[0]; string(entry[4:8]) == "fLaC" {
				streamInfo := mp4Box(entry[36:], "dfLa")[8:]
				clear(streamInfo[4:10])
			}
		}
		_, failure = momentFile.WriteAt(moov, offset)
		return failure
	}
}

// Not a bytes.Buffer: io.Copy would call its ReadFrom and read the whole stream.
type untilMoov struct {
	header []byte
	stop   context.CancelFunc
}

func (streamStart *untilMoov) Write(chunk []byte) (int, error) {
	if mp4Box(streamStart.header, "moov") == nil {
		streamStart.header = append(streamStart.header, chunk...)
		if mp4Box(streamStart.header, "moov") != nil {
			streamStart.stop()
		}
	}
	return len(chunk), nil
}

func codecs(header []byte) (_ string, failure error) {
	// A box cut shorter than its fields panics, and is an error here.
	defer func() {
		if recover() != nil {
			failure = errors.New("the stream's header is cut short")
		}
	}()
	var named []string
	for _, trak := range mp4Boxes(mp4Box(header, "moov")) {
		if string(trak[4:8]) != "trak" {
			continue
		}
		stsd := trak[8:]
		for _, kind := range []string{"mdia", "minf", "stbl", "stsd"} {
			stsd = mp4Box(stsd, kind)
		}
		entry := mp4Boxes(stsd[8:])[0]
		var codec string
		switch kind := string(entry[4:8]); kind {
		case "avc1", "avc3":
			configuration := mp4Box(entry[86:], "avcC")
			codec = fmt.Sprintf("%s.%02x%02x%02x", kind, configuration[1], configuration[2], configuration[3])
		case "hvc1", "hev1":
			configuration := mp4Box(entry[86:], "hvcC")
			codec = fmt.Sprintf("%s.%s%d.%X.%c%d", kind, []string{"", "A", "B", "C"}[configuration[1]>>6], configuration[1]&31,
				bits.Reverse32(binary.BigEndian.Uint32(configuration[2:])), "LH"[configuration[1]>>5&1], configuration[12])
			for _, flags := range bytes.TrimRight(configuration[6:12], "\x00") {
				codec += fmt.Sprintf(".%X", flags)
			}
		case "av01":
			configuration := mp4Box(entry[86:], "av1C")
			depth := 8
			if configuration[2]&0x40 != 0 {
				depth = 10 + 2*int(configuration[2]>>5&1)
			}
			codec = fmt.Sprintf("av01.%d.%02d%c.%02d", configuration[1]>>5, configuration[1]&31, "MH"[configuration[2]>>7], depth)
		case "vp09":
			configuration := mp4Box(entry[86:], "vpcC")
			codec = fmt.Sprintf("vp09.%02d.%02d.%02d", configuration[4], configuration[5], configuration[6]>>4)
		case "mp4a":
			descriptor := mp4Box(entry[36:], "esds")[4:]
			for _, fields := range []int{3, 13, 0} {
				descriptor = descriptor[1:]
				for descriptor[0]&0x80 != 0 {
					descriptor = descriptor[1:]
				}
				descriptor = descriptor[1+fields:]
			}
			codec = fmt.Sprintf("mp4a.40.%d", descriptor[0]>>3)
		case "Opus", "fLaC":
			codec = kind
		default:
			return "", fmt.Errorf("the stream's %s track has no codec string here", kind)
		}
		named = append(named, codec)
	}
	return strings.Join(named, ", "), nil
}

func mp4Box(run []byte, kind string) []byte {
	for _, box := range mp4Boxes(run) {
		if string(box[4:8]) == kind {
			return box[8:]
		}
	}
	return nil
}

func mp4Boxes(run []byte) [][]byte {
	var boxes [][]byte
	for len(run) >= 8 {
		sizeBytes := binary.BigEndian.Uint32(run)
		if sizeBytes < 8 || int64(sizeBytes) > int64(len(run)) {
			break
		}
		boxes = append(boxes, run[:sizeBytes])
		run = run[sizeBytes:]
	}
	return boxes
}
