-- Mihon stores the date a chapter was fetched separately from its upload date.
ALTER TABLE chapters ADD COLUMN date_fetched_at INTEGER;
