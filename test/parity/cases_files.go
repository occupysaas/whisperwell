// Adapted from Zulip: zerver/tests/test_upload.py and zerver/tests/test_attachments.py,
// commit 64fa112d55f151116fdddbfc2d11c62925195c46.
// Copyright 2012-2015 Dropbox, Inc., 2015-2021 Kandra Labs, Inc., and contributors.
// Licensed under the Apache License, Version 2.0.
// Changed for Whisperwell: the questions are asked from outside, over HTTP.

package parity

func init() {
	files := []string{"upload-file", "get-attachments", "remove-attachment", "get-file-temporary-url", "create-channel", "send-message", "get-messages"}
	Cases = append(Cases,
		Case{
			Area: "files", Name: "upload and open", Shows: "Uploading a file, who can open it, and deleting it",
			From: []string{"test_upload.py: FileUploadTest", "test_attachments.py: AttachmentsTests"}, Waits: files,
			Run: func(r *Run) {
				sent := r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/user_uploads", Waits: "upload-file",
					Files: []File{{Name: "notes.txt", Body: "hello notes\n", Type: "text/plain"}}})
				url := sent.Text("url")
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/attachments", Waits: "get-attachments"}).Name("attachment", "attachments[0].id", "notes")
				makeChannel(r, "Ada", "Files", Values{"subscribers": "[{{Ada}},{{Mei}}]"})
				trySending(r, "Mei", Values{"type": "channel", "to": "{{Files}}", "topic": "notes", "content": "see [notes.txt](" + url + ")"}).Name("message", "id", "the file")
				getMessages(r, "Mei", `[["has","attachment"]]`, nil)
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1" + url, Waits: "get-file-temporary-url"})
				r.Send(Request{Who: Session("Mei"), Method: "GET", Path: url})
				// Zulip sends a signed-out browser to sign in. We answer 404, the same as a missing file.
				r.Send(Request{Who: Anyone, Method: "GET", Path: url})
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/user_uploads/1/ab/abcdefghijklmnopqrstuvwx/missing.txt", Waits: "get-file-temporary-url"})
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/user_uploads", Waits: "upload-file"})
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/user_uploads", Waits: "upload-file",
					Files: []File{{Name: "a.txt", Body: "a", Type: "text/plain"}, {Name: "b.txt", Body: "b", Type: "text/plain", Field: "second"}}})
				r.Send(Request{Who: Key("Noam"), Method: "DELETE", Path: "/api/v1/attachments/{notes}", Waits: "remove-attachment"})
				r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: "/api/v1/attachments/{notes}", Waits: "remove-attachment"})
			},
		},
		Case{
			Area: "files", Name: "events", Shows: "The owner hears when a file is uploaded and deleted",
			From: []string{"test_attachments.py: AttachmentsTests"}, Waits: []string{"register-queue", "get-events", "send-message", "upload-file", "get-attachments", "remove-attachment"},
			Run: func(r *Run) {
				q := r.Queue("Mei", "attachment")
				r.Send(Request{Who: Key("Mei"), Method: "POST", Path: "/api/v1/user_uploads", Waits: "upload-file",
					Files: []File{{Name: "notes.txt", Body: "hello notes\n", Type: "text/plain"}}})
				r.Send(Request{Who: Key("Mei"), Method: "GET", Path: "/api/v1/attachments", Waits: "get-attachments"}).Name("attachment", "attachments[0].id", "notes")
				r.Settle()
				q.Read()
				r.Send(Request{Who: Key("Mei"), Method: "DELETE", Path: "/api/v1/attachments/{notes}", Waits: "remove-attachment"})
				r.Settle()
				q.Read()
			},
		},
	)
}
