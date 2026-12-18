-- Allow 1.5K image billing tier in usage_logs and persist audio_pricing on channel_model_pricing.
-- Both changes are backward-compatible with v2.5.13.

ALTER TABLE usage_logs
    DROP CONSTRAINT IF EXISTS usage_logs_image_billing_size_check;

ALTER TABLE usage_logs
    ADD CONSTRAINT usage_logs_image_billing_size_check
    CHECK (
        image_count <= 0
        OR billing_mode = 'video'
        OR COALESCE(video_count, 0) > 0
        OR (
            image_size IS NOT NULL
            AND image_size IN ('1K', '1.5K', '2K', '4K', 'mixed')
        )
    ) NOT VALID;

ALTER TABLE channel_model_pricing
    ADD COLUMN IF NOT EXISTS audio_pricing JSONB;

COMMENT ON COLUMN channel_model_pricing.audio_pricing IS '音频模型结构化定价（按字数分档与视频配音/翻译/音频分轨按分钟计费）';
