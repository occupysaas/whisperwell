package imports

import (
	"context"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/occupysaas/whisperwell/internal/files"
)

// files stores each uploaded file under the address that it had. They are too large for one
// transaction, so each is finished on its own. After a stop here, all are stored again.
func (i *Import) files(ctx context.Context, _ pgx.Tx) error {
	// What an attempt that stopped has stored can be from a damaged copy.
	if _, err := i.DB.Exec(ctx, "DELETE FROM files"); err != nil {
		return err
	}
	missing, odd, saved := 0, 0, int64(0)
	err := i.x.each("attachment", map[string]func(row) error{"zerver_attachment": func(r row) error {
		path, owner, name, created := r.text("path_id"), r.id("owner"), r.text("file_name"), r.time("create_time")
		kind := ""
		if k := maybe[string](r, "content_type"); k != nil {
			kind = *k
		}
		if *r.problem != nil {
			return nil
		}
		if !files.ValidPath(path) {
			odd++
			return nil
		}
		f, err := i.x.file("uploads", path)
		if errors.Is(err, fs.ErrNotExist) {
			missing++
			return nil
		}
		if err != nil {
			r.fail("path_id", "can't be opened")
			return nil
		}
		defer func() { _ = f.Close() }()
		if err := i.Files.Imported(ctx, owner, name, path, kind, created, f); err != nil {
			return private(err)
		}
		saved++
		return nil
	}})
	i.state.leave("files that the export doesn't have", missing)
	i.state.leave("files with an address from a very old Zulip", odd)
	i.state.Saved["files"] = saved
	return err
}
