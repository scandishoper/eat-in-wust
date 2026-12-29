UPDATE "announcements"
SET
	"hero_image_url" = '/assets/announcements/eat-in-wust-logo-2026.png',
	"updated_at" = NOW()
WHERE
	"slug" = 'about-eat-in-wust-new-logo-2026-09'
	AND "hero_image_url" = '/images/announcements/eat-in-wust-logo-2026.webp';
