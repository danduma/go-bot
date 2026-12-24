package apps

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

func (s *Store) processVideo(ctx context.Context, a *Asset, source string) error {
	var probe struct {
		Streams []struct {
			CodecType string `json:"codec_type"`
			CodecName string `json:"codec_name"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
		} `json:"streams"`
		Format struct {
			FormatName string `json:"format_name"`
			Duration   string `json:"duration"`
		} `json:"format"`
	}
	raw, e := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-show_streams", "-show_format", "-of", "json", source).Output()
	if e != nil || json.Unmarshal(raw, &probe) != nil {
		return errors.New("Could not read video; retry processing or download the original")
	}
	compatible := strings.Contains(probe.Format.FormatName, "mp4")
	hasVideo := false
	for _, v := range probe.Streams {
		if v.CodecType == "video" {
			hasVideo = true
			a.Width = v.Width
			a.Height = v.Height
			if v.CodecName != "h264" {
				compatible = false
			}
		}
		if v.CodecType == "audio" && v.CodecName != "aac" {
			compatible = false
		}
	}
	if !hasVideo {
		return errors.New("File does not contain a video stream")
	}
	seconds, _ := strconv.ParseFloat(probe.Format.Duration, 64)
	a.DurationMS = int64(seconds * 1000)
	// Remux compatible input to move its index forward without re-encoding.
	playback := s.assetFile(a.AppID, a.ID, "playback")
	posterSource := source
	if !compatible || a.MIME != "video/mp4" || !videoFastStart(source) {
		args := []string{"-nostdin", "-v", "error", "-y", "-i", source, "-map", "0:v:0", "-map", "0:a:0?"}
		if compatible {
			args = append(args, "-c", "copy")
		} else {
			args = append(args, "-c:v", "libx264", "-preset", "veryfast", "-crf", "23", "-pix_fmt", "yuv420p", "-vf", "scale=trunc(iw/2)*2:trunc(ih/2)*2", "-c:a", "aac")
		}
		args = append(args, "-movflags", "+faststart", "-f", "mp4", playback+".part")
		defer os.Remove(playback + ".part")
		if e = mediaCommand(ctx, "ffmpeg", args...); e != nil {
			return errors.New("Video conversion failed; retry processing or download the original")
		}
		if e = os.Rename(playback+".part", playback); e != nil {
			return e
		}
		a.HasPlayback = true
		posterSource = playback
	}
	thumbnail := s.assetFile(a.AppID, a.ID, "thumbnail")
	defer os.Remove(thumbnail + ".part")
	if e = mediaCommand(ctx, "ffmpeg", "-nostdin", "-v", "error", "-y", "-i", posterSource, "-frames:v", "1", "-vf", "scale=640:640:force_original_aspect_ratio=decrease", "-f", "image2", "-c:v", "mjpeg", thumbnail+".part"); e == nil {
		if os.Rename(thumbnail+".part", thumbnail) == nil {
			a.HasThumbnail = true
		}
	}
	return nil
}

// Read top-level MP4 atom headers without loading the video.
func videoFastStart(path string) bool {
	f, e := os.Open(path)
	if e != nil {
		return false
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return false
	}
	for offset, n := int64(0), 0; offset+8 <= st.Size() && n < 4096; n++ {
		header := make([]byte, 16)
		if _, e = f.ReadAt(header[:8], offset); e != nil {
			return false
		}
		size := int64(binary.BigEndian.Uint32(header[:4]))
		kind := string(header[4:8])
		if kind == "moov" {
			return true
		}
		if kind == "mdat" {
			return false
		}
		if size == 1 {
			if _, e = f.ReadAt(header[8:], offset+8); e != nil && e != io.EOF {
				return false
			}
			size = int64(binary.BigEndian.Uint64(header[8:]))
		}
		if size < 8 || size > st.Size()-offset {
			return false
		}
		offset += size
	}
	return false
}
