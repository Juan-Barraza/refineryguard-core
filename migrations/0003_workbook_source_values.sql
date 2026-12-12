BEGIN;

-- The workbook uses blank installed quantities for plan-driven materials.
ALTER TABLE core.materials
    ALTER COLUMN installed_quantity DROP NOT NULL,
    ALTER COLUMN installed_quantity DROP DEFAULT,
    ADD CONSTRAINT materials_stocked_installed_required
        CHECK (class IN ('D', 'E') OR installed_quantity IS NOT NULL);

-- The theoretical trigger is fractional. The operational trigger remains an integer.
ALTER TABLE core.stock_policies
    DROP CONSTRAINT stock_policies_theoretical_pp_check,
    ALTER COLUMN theoretical_pp TYPE numeric(20,6),
    ADD CONSTRAINT stock_policies_theoretical_pp_nonnegative CHECK (theoretical_pp >= 0);

INSERT INTO core.schema_migrations (version, description)
VALUES ('0003', 'Preserve absent D/E installed quantities and fractional theoretical PP');

COMMIT;
