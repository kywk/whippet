-- Codes and parameters of platform sentences inside content. NULL for free text and earlier rows.
ALTER TABLE public.messages ADD COLUMN notices jsonb;
