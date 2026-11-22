package media

import "testing"

func TestExtractMetaDataIgnoresAttachedCoverArt(t *testing.T) {
	raw := `{
		"streams": [
			{"codec_type":"video","codec_name":"png","width":200,"height":200,"disposition":{"attached_pic":1}},
			{"codec_type":"video","codec_name":"h264","width":1920,"height":1080,"r_frame_rate":"30/1","duration":"12.5"},
			{"codec_type":"audio","codec_name":"aac","duration":"12.5"}
		],
		"format": {"duration":"12.5","format_name":"mov,mp4,m4a,3gp,3g2,mj2","size":"4096"}
	}`

	meta, err := ExtractMetaData(raw)
	if err != nil {
		t.Fatalf("ExtractMetaData: %v", err)
	}
	if meta.Width != 1920 || meta.Height != 1080 {
		t.Fatalf("dimensions = %dx%d, want 1920x1080", meta.Width, meta.Height)
	}
	if meta.VideoCodec != "h264" {
		t.Fatalf("video codec = %q, want h264", meta.VideoCodec)
	}
	if meta.Duration != 12.5 {
		t.Fatalf("duration = %v, want 12.5", meta.Duration)
	}
}

func TestExtractMetaDataFallsBackToStreamDuration(t *testing.T) {
	raw := `{
		"streams": [
			{"codec_type":"video","codec_name":"h264","width":640,"height":360,"r_frame_rate":"24/1","duration":"7.25"}
		],
		"format": {"format_name":"matroska,webm","size":"1024"}
	}`

	meta, err := ExtractMetaData(raw)
	if err != nil {
		t.Fatalf("ExtractMetaData: %v", err)
	}
	if meta.Duration != 7.25 {
		t.Fatalf("duration = %v, want 7.25", meta.Duration)
	}
}

func TestExtractMetaDataStillImage(t *testing.T) {
	raw := `{
		"streams": [
			{"codec_type":"video","codec_name":"png","width":320,"height":240}
		],
		"format": {"format_name":"png_pipe","size":"512"}
	}`

	meta, err := ExtractMetaData(raw)
	if err != nil {
		t.Fatalf("ExtractMetaData: %v", err)
	}
	if meta.Width != 320 || meta.Height != 240 {
		t.Fatalf("dimensions = %dx%d, want 320x240", meta.Width, meta.Height)
	}
	if meta.Duration != 0 {
		t.Fatalf("still image duration = %v, want 0", meta.Duration)
	}
}
