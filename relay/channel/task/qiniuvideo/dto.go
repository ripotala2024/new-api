package qiniuvideo

// submitRequest 是发往 /queue/fal-ai/{model} 的请求体。
//
// 模型名不在请求体里，而是拼在 URL 路径上，这点与仓库内其他视频适配器相反。
type submitRequest struct {
	Prompt string `json:"prompt"`
	// Duration 是带单位的秒数字符串，上游只接受 "4s" / "6s" / "8s"。
	// 传整数会被拒（cannot unmarshal number into field of type string），
	// 传 "1" 这类无单位值会被拒（duration must be one of: 4s, 6s, 8s）。
	Duration string `json:"duration,omitempty"`
	// GenerateAudio 控制是否生成音轨。实测省略时上游默认生成音频，
	// 因此需要显式传 false 才能落到无声档位。
	GenerateAudio *bool `json:"generate_audio,omitempty"`
	// Resolution 形如 "720p" / "1080p" / "4k"。
	Resolution string `json:"resolution,omitempty"`
	// AspectRatio 形如 "16:9"。
	AspectRatio string `json:"aspect_ratio,omitempty"`
	// ImageURL 提供时作为首帧，走图生视频。
	ImageURL string `json:"image_url,omitempty"`
}

// submitResponse 是提交成功后的响应体。
//
// 上游同时给出三个绝对地址，但本适配器只记录 RequestID 并自行拼接查询地址，
// 避免把上游域名透给客户端，也避免上游换域名时轮询直接失效。
type submitResponse struct {
	Status      string `json:"status"`
	RequestID   string `json:"request_id"`
	ResponseURL string `json:"response_url"`
	StatusURL   string `json:"status_url"`
	CancelURL   string `json:"cancel_url"`
}

// statusResponse 是 {status_url} 的响应体。
type statusResponse struct {
	Status        string    `json:"status"`
	QueuePosition int       `json:"queue_position"`
	Logs          []any     `json:"logs"`
	Error         *falError `json:"error,omitempty"`
	Detail        string    `json:"detail,omitempty"`
}

// resultResponse 是 {response_url} 的响应体，仅在任务完成后有内容。
type resultResponse struct {
	Video  *videoPayload `json:"video,omitempty"`
	Error  *falError     `json:"error,omitempty"`
	Detail string        `json:"detail,omitempty"`
}

type videoPayload struct {
	URL         string `json:"url"`
	Duration    int    `json:"duration"`
	ContentType string `json:"content_type"`
	FileName    string `json:"file_name,omitempty"`
	FileSize    int64  `json:"file_size,omitempty"`
}

type falError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

// errorEnvelope 覆盖七牛在网关层直接返回的错误形状（非 fal 队列格式）。
type errorEnvelope struct {
	Error *falError `json:"error,omitempty"`
}
