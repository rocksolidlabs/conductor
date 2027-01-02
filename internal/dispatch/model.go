package dispatch

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The row types and every bound of the schema (docs/plans/dispatch.md,
// the schema table). Each bound is a named constant here and nowhere
// else; every text field's rule is one entry of fieldRules, which
// checkField applies and model_test.go walks at each bound and one past
// it. A bound is checked on a local write alone: a merge never refuses a
// replicated add (the field rules), so a set may stand past its bound
// after one, and it refuses further local adds until it is under the
// bound again (checkCount).

// The bounds of a project. A character is a Unicode code point; a KiB is
// 1,024 bytes of UTF-8.
const (
	// MaxProjectName bounds a project's name, in characters.
	MaxProjectName = 60
	// MaxProjectDescription bounds a project's description (Markdown), in
	// bytes.
	MaxProjectDescription = 16 << 10
	// MaxCwd bounds a project's folder, in bytes: a path kept as text and
	// resolved by nothing here, only when something launches from it
	// (Program item DS2).
	MaxCwd = 4096
	// MaxTrackerURL bounds an external tracker's URL, in bytes.
	MaxTrackerURL = 2 << 10
)

// The bound of a person.
const (
	// MaxPersonName bounds a person's name, in characters.
	MaxPersonName = 60
)

// The bounds of a ticket.
const (
	// MaxTicketTitle bounds a ticket's title, in characters.
	MaxTicketTitle = 200
	// MaxTicketDescription bounds a ticket's description (Markdown), in
	// bytes.
	MaxTicketDescription = 64 << 10
	// MaxAcceptance bounds a ticket's acceptance criteria (Markdown), in
	// bytes.
	MaxAcceptance = 16 << 10
	// MaxAcceptedNote bounds an acceptance's note (Markdown), in
	// characters.
	MaxAcceptedNote = 1000
	// MaxPriority is the highest priority (urgent); none is 0.
	MaxPriority = 4
	// MaxAssignees bounds a ticket's assignees.
	MaxAssignees = 8
	// MaxTicketLabels bounds a ticket's labels.
	MaxTicketLabels = 20
)

// The bounds of a label, a milestone, a relation and a comment.
const (
	// MaxLabelName bounds a label's name, in characters.
	MaxLabelName = 40
	// MaxLabels bounds a project's live labels.
	MaxLabels = 100
	// MaxMilestoneName bounds a milestone's name, in characters.
	MaxMilestoneName = 60
	// MaxMilestoneDescription bounds a milestone's description
	// (Markdown), in bytes.
	MaxMilestoneDescription = 4 << 10
	// MaxMilestones bounds a project's live milestones.
	MaxMilestones = 100
	// MaxRelations bounds a ticket's live relations whose other end is
	// live: one to a deleted ticket is inactive and counts for nothing.
	MaxRelations = 100
	// MaxCommentBody bounds a comment's body (Markdown), in bytes.
	MaxCommentBody = 16 << 10
	// MaxComments bounds a ticket's comments.
	MaxComments = 2000
)

// The bounds of an attachment, a link and a view.
const (
	// MaxAttachmentName bounds an attachment's name, in bytes.
	MaxAttachmentName = 255
	// MaxContentType bounds an attachment's content type as given, in
	// bytes.
	MaxContentType = 100
	// MaxAttachmentSize bounds an attachment's content, in bytes.
	MaxAttachmentSize = 16 << 20
	// MaxAttachments bounds a ticket's attachments.
	MaxAttachments = 50
	// MaxLinkRef bounds a link's reference, in bytes.
	MaxLinkRef = 2 << 10
	// MaxLinkURL bounds a link's URL, in bytes.
	MaxLinkURL = 2 << 10
	// MaxLinkNote bounds a link's note (Markdown), in characters.
	MaxLinkNote = 1000
	// MaxLinks bounds a ticket's live links.
	MaxLinks = 50
	// MaxViewName bounds a saved view's name, in characters.
	MaxViewName = 60
	// MaxViewQuery bounds a saved view's query (JSON), in bytes, as
	// stored.
	MaxViewQuery = 8 << 10
	// MaxViews bounds the live saved views.
	MaxViews = 200
)

// The bounds of the log, the receipts, the hierarchy and an operation.
const (
	// MaxChangeValue bounds a change row's value and prior, in bytes: a
	// text value meets it by its field's bound, a structured one by its
	// shape (the largest, a link's add, is under 16 KiB with every field
	// at its bound, which model_test.go measures), and a remove's prior,
	// the tags of the adds it removes, by going into as many rows as it
	// needs (recordRemove).
	MaxChangeValue = 64 << 10
	// MaxReceipt bounds a receipt's JSON, a repeat's answer included.
	MaxReceipt = 4 << 10
	// maxReceiptWords bounds a refusal's words in a receipt, in
	// characters; they are cut further by their size as JSON (fitWords)
	// when the receipt would not fit MaxReceipt, so a refusal that quotes
	// its input, or a read-only store's why, stays inside.
	maxReceiptWords = 1000
	// maxReceipts is how many receipts the store keeps: the newest,
	// prune dropping the rest. A resend older than that is answered by
	// the changes log, which keeps the operation's identity for good.
	maxReceipts = 20000
	// MaxParentDepth is how long a parent chain may be, in tickets, from
	// the deepest ticket of a subtree to the root.
	MaxParentDepth = 8
	// MaxByName bounds the display name an operation records as by, and
	// a row as created_by, in characters: a person's name's bound.
	MaxByName = 60
	// MaxActor bounds an operation's actor, in bytes: admin, merge, and
	// agent:<member> at most 46 (a crew member's name is at most 40
	// characters). Every change row records it, and a member's add
	// carries it in the tag a later remove names in its prior, so an
	// actor with no bound could make that remove too large to write, and
	// its member impossible to remove. It is at most MaxByName, so an
	// actor a row records as created_by in place of a display name
	// (Op.author) meets that field's bound too.
	MaxActor = 60
)

// The bounds of a plan revision (plans.go; docs/plans/dispatch-evidence.md,
// "A plan revision's body"). A revision's body is checked part by part
// and then whole, encoded: MaxPlanBody is a bound the proposal checks,
// not one every part at its own bound fits under (an agent's command may
// hold 32 arguments of 4 KiB, so twelve agents' commands alone can pass
// it).
const (
	// MaxPlans bounds a ticket's revisions, whatever their state.
	MaxPlans = 100
	// MaxTicketApproved bounds the approved revisions a ticket's read
	// carries (TicketView.Approved), the newest: a local write leaves one
	// at most, a merge may leave more (up to MaxPlans), and the read keeps
	// its bound with this many at their escaped worst (internal/api's
	// largest ticket). Plans reads every one.
	MaxTicketApproved = 10
	// MaxPlanBody bounds a revision's body, in bytes, as stored.
	MaxPlanBody = 2 << 20
	// MaxPlanReply bounds a revision's read, its summary beside its body
	// as the bytes it is kept as: the largest summary, every text at its
	// escaped worst, beside a body at MaxPlanBody is under it
	// (model_test.go). Exported for the API and the CLI.
	MaxPlanReply = 3 << 20
	// MaxPlanAgents bounds a body's agents: one per agent a crew's
	// members name, and a crew has at most 12 members.
	MaxPlanAgents = 12
	// MaxPlanReferences bounds a body's source references.
	MaxPlanReferences = 20
	// MaxReferencePath bounds a reference's path, in bytes.
	MaxReferencePath = 1024
	// MaxReferenceNote bounds a reference's note, in characters.
	MaxReferenceNote = 200
	// MaxPlanAttachments bounds the attachments a revision hands over.
	MaxPlanAttachments = 8
	// MaxPlanAttachmentBytes bounds their content together, in bytes.
	MaxPlanAttachmentBytes = 16 << 20
	// MaxPlanComments bounds the comments a revision hands over.
	MaxPlanComments = 20
	// MaxPlanCommentBytes bounds their bodies together, in bytes.
	MaxPlanCommentBytes = 64 << 10
	// MaxPlanConstraints bounds a revision's constraints (Markdown), in
	// bytes.
	MaxPlanConstraints = 8 << 10
	// MaxPlanDecisions bounds the decisions a revision names.
	MaxPlanDecisions = 10
	// MaxDecisionQuestion bounds a decision's question, in characters.
	MaxDecisionQuestion = 500
	// MaxDecisionBefore bounds the tasks that wait on a decision.
	MaxDecisionBefore = 8
	// MaxPlanNote bounds a revision's note (Markdown), in bytes.
	MaxPlanNote = 4 << 10
	// MaxCrewName bounds the name of a revision's crew, in characters:
	// a saved crew's (internal/crew's maxName).
	MaxCrewName = 60
	// MaxApprovedNote bounds an approval's note (Markdown), in
	// characters: the rationale.
	MaxApprovedNote = 1000
	// MaxManifestFile bounds a body's file-form project manifest as
	// encoded, in bytes: the engine's maxManifestJSON.
	MaxManifestFile = 64 << 10
)

// The bounds of a delivery link's candidate and its verification receipt
// (Program item DS2's PR-9 writes them; the columns are version 2's).
const (
	// MaxLinkCandidate bounds a delivery link's candidate,
	// <run>/<task>/<n>@<commit>, in bytes.
	MaxLinkCandidate = 200
	// MaxLinkVerified bounds a delivery link's verification receipt
	// (JSON), in bytes, as stored: 16 receipts with their where.
	MaxLinkVerified = 8 << 10
)

// The bounds of a launch (launches.go, package.go;
// docs/plans/dispatch-evidence.md, "Operations" and "The package").
const (
	// MaxLaunches bounds a ticket's launches, whatever their state.
	MaxLaunches = 200
	// MaxPackage bounds a launch's package as stored, in bytes: every part
	// at its bound with every text at its escaped worst is under it
	// (package_test.go measures it). The ledger's runs.package has the
	// same bound. Version 2's source and evidence (Program item IN1a)
	// raised it from 512 KiB.
	MaxPackage = 640 << 10
	// MaxPackageEvidence bounds the links a revision names as evidence,
	// the package's bound on attachments; MaxEvidenceNote one's note as
	// the package holds it, in characters, cut with "…" as a reference's
	// is.
	MaxPackageEvidence = 8
	MaxEvidenceNote    = 200
	// MaxPackageSource bounds a package's source as encoded, in bytes:
	// the steps to reproduce at their escaped worst (16 KiB) and the rest,
	// the page and host at their escaped worst among it, under 6 KiB
	// (package_test.go measures it).
	MaxPackageSource = 24 << 10
	// MaxPackageEvidenceJSON bounds a package's evidence as encoded, in
	// bytes: eight links, each a page of MaxLinkURL and a note of
	// MaxEvidenceNote, at their escaped worst.
	MaxPackageEvidenceJSON = 48 << 10
	// MaxLaunchLabel bounds a launch's label, the run's own name, in
	// characters: a managed run's label's bound.
	MaxLaunchLabel = 60
	// MaxLaunchWhy bounds why a launch failed, in characters.
	MaxLaunchWhy = 2000
	// MaxLaunchAgents bounds a launch's agents as stored (JSON), in bytes:
	// one per member, each its agent and the version its identity probe
	// reported, twelve at their bounds and escaped worst under it.
	MaxLaunchAgents = 4 << 10
	// MaxLaunchAgentVersion bounds the version a launch's agent reported,
	// in bytes; a longer one is cut.
	MaxLaunchAgentVersion = 100
	// MaxPackageBlockers bounds the blocking tickets a package names, the
	// open ones first; BlockersTotal counts them all.
	MaxPackageBlockers = 20
	// MaxAttachmentFile bounds the portable part of the name an
	// attachment is written under in an attempt (NN-<portable>), in bytes.
	MaxAttachmentFile = 64
)

// The bounds of a review, its findings and their marks (reviews.go;
// docs/plans/review-repair.md, "Bounds"). The texts follow a review
// task's (internal/crew's maxFindings, maxSummary, maxFindingText) and a
// quote's (the F7 card's, numbers kept apart from internal/proto, which
// Dispatch does not import).
const (
	// MaxReviews bounds a ticket's reviews, whatever their verdict.
	MaxReviews = 500
	// MaxReviewFindings bounds a review's findings.
	MaxReviewFindings = 50
	// MaxReviewSummary bounds a review's summary (Markdown), in
	// characters.
	MaxReviewSummary = 4000
	// MaxFindingMessage bounds a finding's words (Markdown), in
	// characters.
	MaxFindingMessage = 1000
	// MaxFindingResolution bounds the resolution a finding asks for
	// (Markdown), in characters.
	MaxFindingResolution = 1000
	// MaxFindingPath bounds a finding's path, in bytes.
	MaxFindingPath = 1024
	// MaxAnchorLines bounds the lines a finding keeps as the person saw
	// them.
	MaxAnchorLines = 12
	// MaxAnchorLine bounds one of those lines, in bytes.
	MaxAnchorLine = 200
	// MaxFindingLine is the highest line number a finding names; the
	// lowest is 1.
	MaxFindingLine = 10_000_000
	// MaxMarks bounds a finding's marks.
	MaxMarks = 50
	// MaxMarkNote bounds a mark's note (Markdown), in characters.
	MaxMarkNote = 1000
	// MaxMarkLocated bounds what a mark keeps of where the finding's
	// lines were on its candidate (located, the server's JSON), in bytes
	// as stored.
	MaxMarkLocated = 4 << 10
	// MaxCheckExcerpt bounds a check finding's tail (the ledger's last
	// bytes of the receipt's log) and its quote, in bytes each.
	MaxCheckExcerpt = 2 << 10
	// MaxCheckError bounds a check finding's words of its receipt's
	// failure (the ledger's error), in bytes: the engine's own bound on
	// them (session.MaxAttentionMessage).
	MaxCheckError = 500
	// MaxCheckArgv bounds the arguments a check finding's receipt keeps of
	// its check's argv.
	MaxCheckArgv = 32
	// MaxCheckRef bounds a check finding's receipt (check_ref, JSON), in
	// bytes as stored, so that a finding's create row with it stays under
	// MaxChangeValue (reviews_test.go measures it). Its tail and its quote
	// at their bounds and escaped worst (12 KiB each) and its failure's
	// words (3 KiB) beside the rest are under it, but not the argv a check
	// may have: 8 KiB of control characters is some 48 KiB as JSON. So the store cuts the argv kept
	// to fit and marks it cut (fitCheckRef), the whole argv the ledger's.
	MaxCheckRef = 32 << 10
	// MaxReviewTries bounds the tries of a request's application: the
	// first and four sent again.
	MaxReviewTries = 5
	// MaxReviewWhy bounds why a request's application was refused, in
	// characters (a longer one is cut).
	MaxReviewWhy = 2000
	// MaxReviewDetail bounds a review as its detail read encodes it
	// (Go's JSON, its escapes counted: a '<' is six bytes), its findings
	// with it and no mark yet, measured at the submit; a review past it is
	// refused bound. With a latest mark per finding beside it, the read
	// stays under MaxReviewReply.
	MaxReviewDetail = 512 << 10
	// MaxReviewReply bounds a review's detail read (Review), whatever
	// marks follow its submit.
	MaxReviewReply = 1 << 20
	// ReviewsPerPage is a page of a ticket's reviews (Reviews), newest
	// first: twenty summaries at their bounds are under MaxReviewsReply.
	ReviewsPerPage = 20
	// MaxReviewsReply bounds a page of a ticket's reviews.
	MaxReviewsReply = 1 << 20
	// MarksPerPage is the most marks a page of a finding's marks holds
	// (Marks), fewer when the next would pass MaxMarksReply.
	MarksPerPage = 20
	// MaxMarksReply bounds a page of a finding's marks as it encodes them;
	// one mark at its bounds is far under it, so a page always holds one.
	MaxMarksReply = 256 << 10
	// FindingsPerPage is the most findings a page of a ticket's findings
	// holds (Findings), fewer when the next would pass MaxFindingsReply.
	FindingsPerPage = 100
	// MaxFindingsReply bounds a page of a ticket's findings as the API
	// encodes it: each finding as the store reads it and, beside it,
	// FindingReplyReserve for what the API adds to it (where its lines are
	// on the candidate asked, the repair attempts' claims).
	MaxFindingsReply = 1 << 20
	// FindingReplyReserve is the room a page of findings keeps beside each
	// finding for what the API adds to it.
	FindingReplyReserve = 48 << 10
)

// The bounds of a ticket's linked issue, its field owners, its reads and
// its links' reads (Program item IN1a, docs/plans/tracker-linking.md,
// "internal/dispatch"). A snapshot's strings have had their control
// characters but \t and \n dropped (cleanText), so each is at most twice
// its bytes escaped.
const (
	// MaxExternalID bounds a ticket's linked item's identity,
	// <system>:<host>:<node id>, in bytes: a system's 16, a host's 253 and
	// a node id's 100 beside their two colons.
	MaxExternalID = 371
	// MaxExternalURL bounds the linked item's page, in bytes.
	MaxExternalURL = 2 << 10
	// MaxExternalSnapshot bounds a ticket's snapshot as encoded, in bytes:
	// every part at its bound with every text at its escaped worst is
	// under it (model_test.go, TestSnapshotBound), and it fits a change row.
	MaxExternalSnapshot = 40 << 10
	// MaxAuthority bounds a ticket's field owners as encoded, in bytes.
	MaxAuthority = 256
	// MaxClosedOn bounds the read a gated close rested on as encoded, in
	// bytes: the link by its id, the merge's time and commit and the read's
	// time come to under 200 bytes at their bounds (ClosedOn keeps no URL;
	// TestGatedCloseOnALongDeliveryURL measures it).
	MaxClosedOn = 1 << 10
	// MaxExternalHost bounds a tracker's host name, in bytes (a DNS name's
	// bound), a port beside it in a test.
	MaxExternalHost = 253
	// MaxNodeID bounds a system's stable id of an item, in bytes.
	MaxNodeID = 100
	// MaxRemoteID bounds an identity the remote system gives (an account's,
	// an item's database id, a repository's), opaque text, in bytes.
	MaxRemoteID = 64
	// MaxSnapshotSpace bounds a repository's owner/name, in bytes.
	MaxSnapshotSpace = 200
	// MaxSnapshotItemID bounds an item's number as text, in bytes.
	MaxSnapshotItemID = 20
	// MaxSnapshotTitle bounds the system's whole title kept in a snapshot,
	// in bytes; a ticket's own title is MaxTicketTitle characters of it.
	MaxSnapshotTitle = 1024
	// MaxSnapshotLabels bounds the labels a snapshot names, the rest
	// counted in labelsTotal; MaxSnapshotLabel one name, in bytes.
	MaxSnapshotLabels = 20
	MaxSnapshotLabel  = 100
	// MaxSnapshotAssignees bounds the accounts a snapshot names;
	// MaxSnapshotLogin one account's name, in bytes (GitHub's 39).
	MaxSnapshotAssignees = 20
	MaxSnapshotLogin     = 39
	// MaxSnapshotName bounds a snapshot's milestone and base branch, in
	// bytes.
	MaxSnapshotName = 255
	// MaxRepro bounds an item's steps to reproduce, in bytes.
	MaxRepro = 8 << 10
	// MaxImportImages bounds the images an import's manifest holds: the
	// package's bound on attachments handed over.
	MaxImportImages = 8
	// MaxImageID bounds an image's id, its URL without query or fragment,
	// in bytes: an image whose id is longer is left out of the manifest.
	MaxImageID = 512
	// MaxValidator bounds a read's validator (an ETag), in bytes.
	MaxValidator = 200
	// MaxReadError bounds a read's failure in words, in characters.
	MaxReadError = 200
	// MaxLinkChecks bounds the checks a link's read keeps, and
	// MaxLinkChecksJSON them as encoded, in bytes.
	MaxLinkChecks     = 100
	MaxLinkChecksJSON = 32 << 10
	// MaxChecksIncomplete bounds why a link's checks are not whole as
	// encoded, in bytes: at most MaxIncompleteWords reasons of at most
	// MaxIncompleteWord bytes each, and the count of checks omitted.
	MaxChecksIncomplete = 1 << 10
	MaxIncompleteWords  = 8
	MaxIncompleteWord   = 120
	// MaxCheckName bounds a check's name and its app's, in bytes.
	MaxCheckName = 200
	// MaxLinkReadSummary bounds one link's read as a ticket's read carries
	// it (LinkReadSummary), at its escaped worst as the route encodes it
	// (encodeValue and the API's writeDispatch: Go's JSON with HTML
	// escaping off, so the words' worst is U+2028, six bytes a character),
	// in bytes: it measures 1,668 at its worst (TestTicketReplyBound).
	MaxLinkReadSummary = 2 << 10
	// MaxTicketExternalParts bounds what this version adds to a ticket's
	// read (the snapshot, the owners, the linked issue's read, closed_on, a
	// summary per live link, the source, the identity, the page, the
	// authority and the close policy's merged with its words, and the
	// newest MaxTicketPublications publications with the count of older
	// ones that need a person), measured as the reply the route returns at
	// its escaped worst less the same read as main's would hold it, in
	// bytes: the measure, 218,123 bytes (the snapshot 34,186 of them, fifty
	// summaries, each with the time of checks kept from an earlier read,
	// and ten publications most of the rest, the page 2,065 and the merged
	// words 2,100), rounded up to a KiB or two
	// (TestTicketReplyBound finds the parts from TicketView's type and
	// holds the bound within 4 KiB of the measure). The room the API's
	// MaxTicketReply keeps for it.
	MaxTicketExternalParts = 214 << 10
	// MaxAgentExternalParts bounds the same parts of a ticket's read as an
	// agent reads it (ForAgent: the snapshot without what was written on
	// the item but its steps to reproduce, quoted, and the linked issue's
	// read without its validators), measured as MaxTicketExternalParts is,
	// at the admin's worst and at the agent's own (the steps at the
	// quote's worst, every account a login at its longest), and
	// rounded up to a KiB or two (TestTicketReplyBound holds it within 4
	// KiB of the measure): the room the API's MaxTicketReply keeps for
	// them beside an agent's copy of the rest, whose description a quote
	// can make three times its size as JSON (internal/api's
	// TestTheLargestTicketForAnAgentIsUnderItsBound).
	MaxAgentExternalParts = 207 << 10
	// MaxMergedReadAge is how old a link's read may be for the close
	// policy's merged: the close route's own read is what counts.
	MaxMergedReadAge = 5 * time.Minute
)

// The bounds of a capture (captures.go, Program item PV1,
// docs/plans/browser-evidence.md "Bounds"), in bytes unless they say
// characters, each enforced by the store on every write.
const (
	MaxCaptureAnnotations = 20
	MaxAnnotationNote     = 4000 // characters
	MaxCaptureURL         = 2 << 10
	MaxCaptureTitle       = 200 // characters
	MaxElementText        = 1 << 10
	MaxSelector           = 1 << 10
	// MaxElementName bounds each of an element's tag, accessible name, id,
	// role and classes (joined by spaces).
	MaxElementName       = 1 << 10
	MaxElementAttributes = 32
	MaxAttributeName     = 64
	MaxAttributeValue    = 512
	MaxElementHTML       = 12 << 10
	MaxNeighbourhood     = 24 << 10
	MaxAncestors         = 12
	MaxAncestor          = 512 // each, as encoded
	MaxStyles            = 64
	MaxStyleValue        = 256
	MaxHints             = 8
	MaxHintFile          = 1 << 10
	MaxHintComponent     = 256
	// MaxHintLine bounds a hint's and a source's line and column, and an
	// element's motion: the largest integer the bridge's JavaScript holds
	// exactly, its own bound.
	MaxHintLine = 1<<53 - 1
	// MaxElementWord bounds the report's short words the plan names no
	// bound for: a style's property, a hint's how, a cut's step (a state's
	// words are bound as a name is, the bridge's own bound).
	MaxElementWord = 64
	// MaxChangedPaths and MaxChangedPathsBytes cut a tree's changed paths,
	// at whichever comes first, as encoded; the count stays whole.
	MaxChangedPaths      = 200
	MaxChangedPathsBytes = 16 << 10
	// MaxChangedCount bounds a tree's changed paths as counted, the
	// selection's read's and the save's.
	MaxChangedCount = 1 << 24
	MaxUserAgent    = 512
	MaxCaptureScope = 2 << 10 // as encoded
	// MaxDeclaredRevision bounds what a page declares it serves:
	// <commit>[+<content>] in hex.
	MaxDeclaredRevision = 128
	MaxElementReport    = 32 << 10 // as encoded (measure)
	MaxCaptureDocument  = 2 << 20  // as encoded
	MaxCaptureImage     = 4 << 20
	MaxCaptureImageSide = 4096 // pixels
	MaxImageWhy         = 500  // characters
	MaxCaptureSends     = 50   // a capture's
	MaxCaptures         = 5000 // live in the store
	MaxAnnotationSets   = 50   // a capture's
	// MaxSendRequest bounds a send's request as kept, and the send
	// route's body: 4,000 characters of a question or a summary in any
	// script (4 bytes each in UTF-8, 6 where JSON escapes one) with the
	// rest of a body or a request.
	MaxSendRequest = 32 << 10
	MaxSendTarget  = 100
	MaxSendWhy     = 2000 // characters
	MaxSendCancels = 10   // a send's
	// MaxRectCoord bounds a box's or a rectangle's numbers either way, in
	// pixels.
	MaxRectCoord = 1 << 20
	// MaxScroll bounds a frame's scroll either way, in pixels: what a
	// browser scrolls to (Chromium's largest layout, 2^25).
	MaxScroll = 1 << 25
	// MaxCapturePage bounds a page of captures or of sends a read gives.
	MaxCapturePage = 100
)

// The bounds of the reads (query.go, and the composite reads of a
// ticket and of the projects).
const (
	// DefaultListLimit is a list's page when a query names none.
	DefaultListLimit = 100
	// MaxListLimit bounds a list's page, in tickets.
	MaxListLimit = 200
	// MaxQueryText bounds a list's search, in characters.
	MaxQueryText = 200
	// MaxFilterValues bounds the values one of a filter's lists names
	// (statuses, priorities, labels, assignees, horizons): a project's
	// labels are at most MaxLabels.
	MaxFilterValues = 100
	// MaxTicketChildren is how many of a ticket's live children its read
	// carries, the first by number; the rest are listed (Children).
	MaxTicketChildren = 50
	// MaxTicketComments is how many of a ticket's comments its read
	// carries, the last; the rest are paged (Comments).
	MaxTicketComments = 50
	// MaxTicketRelations is how many of a ticket's relations its read
	// carries: the active ones first, then those whose other end is
	// deleted, each in the order Relations reads them, which reads the
	// rest. A local write keeps a ticket's active relations within
	// MaxRelations, but a relation to a deleted ticket counts for nothing
	// toward it and an undelete or a merge may take a ticket past it, so a
	// ticket may hold any number: its read carries this many and says how
	// many there are.
	MaxTicketRelations = MaxRelations
	// DefaultHistoryPage is a page of a ticket's history when a read names
	// none, in changes.
	DefaultHistoryPage = 100
	// MaxHistoryPage bounds a page of a ticket's history, in changes.
	MaxHistoryPage = 500
	// maxHistoryText bounds the text of a page of a ticket's history: the
	// values and priors of its changes, each up to MaxChangeValue, so 500
	// of them could hold 64 MiB. A page ends before the change that would
	// take it past this, its first change whatever its size, and the next
	// page goes on from there.
	maxHistoryText = 1 << 20
	// MaxProjectPage bounds a page of the projects, which is also its size
	// when a read names none.
	MaxProjectPage = 200
)

// A ticket's statuses (Owner decisions, 4: six, fixed in this item).
// Any status may follow any other, but done is entered only when the
// project's close policy is met (EditTicket's gate, acceptance.go); a
// move to done or cancelled sets closed_at, a move out of them clears
// it.
const (
	TicketBacklog    = "backlog"
	TicketReady      = "ready"
	TicketInProgress = "in_progress"
	TicketInReview   = "in_review"
	TicketDone       = "done"
	TicketCancelled  = "cancelled"
)

// Statuses is a ticket's statuses in a board's order.
var Statuses = []string{TicketBacklog, TicketReady, TicketInProgress, TicketInReview, TicketDone, TicketCancelled}

// closed reports whether a status closes its ticket.
func closed(status string) bool { return status == TicketDone || status == TicketCancelled }

// TicketClosed reports whether a ticket in status is closed (done or
// cancelled): an approval on it no longer needs anyone (OpenPlans).
func TicketClosed(status string) bool { return closed(status) }

// Priorities names a ticket's priorities by their value, 0 (none) to
// MaxPriority (urgent).
var Priorities = []string{"none", "low", "medium", "high", "urgent"}

// A ticket's horizons, the roadmap's columns: Now, Next, Later, and ""
// for not planned.
const (
	HorizonNone  = ""
	HorizonNow   = "now"
	HorizonNext  = "next"
	HorizonLater = "later"
)

// Horizons is the horizons in a roadmap's order, not planned first.
var Horizons = []string{HorizonNone, HorizonNow, HorizonNext, HorizonLater}

// A project's trackers: native, or a pointer at an external one by its
// URL (Owner decisions, 12: a kind and a URL in this item).
const (
	TrackerNative   = "native"
	TrackerExternal = "external"
)

// What a project's close policy may require before a ticket is done:
// the owner's acceptance, a delivery link, and verified, a live delivery
// link naming a candidate whose recorded receipt passed (Program item
// DS2, docs/plans/dispatch-evidence.md, Owner decisions, 12; delivery.go).
const (
	RequireAcceptance = "acceptance"
	RequireDelivery   = "delivery"
	RequireVerified   = "verified"
	// RequireMerged is a live delivery link whose pull request GitHub says
	// is merged, by a read of the link at most MaxMergedReadAge old
	// (Program item IN1a, reads.go). The API reads a close's delivery
	// links first when a project's policy names it (dispatch_external.go).
	RequireMerged = "merged"
)

// CloseRequirements is the requirements in their order in a policy.
var CloseRequirements = []string{RequireAcceptance, RequireDelivery, RequireVerified, RequireMerged}

// offeredRequirements is the requirements a project's policy may name on
// a local write: every one, merged since the close route reads GitHub
// (docs/plans/tracker-linking.md, PR-4).
var offeredRequirements = CloseRequirements

// The kinds of a relation: "depends on" is blocks read from the other
// end.
const (
	RelationBlocks  = "blocks"
	RelationRelates = "relates"
)

// RelationKinds is the kinds of a relation.
var RelationKinds = []string{RelationBlocks, RelationRelates}

// LabelColors is the twelve colours a label may have, by name: the UI
// maps each to one of the brand's scales (docs/design/brand.md) at a
// shade, so the store keeps a name and never a value a client chose.
var LabelColors = []string{"gray", "brown", "red", "orange", "amber", "yellow", "lime", "green", "teal", "cyan", "blue", "indigo"}

// The kinds of a link. DS2 adds no kind of its own (a revision is a
// record of its own, a candidate is named by the delivery that delivers
// it). LinkDecision is reserved for Program item DR1's durable decision
// records: refused on a local write, kept when a merge brings one.
const (
	LinkDelivery = "delivery"
	LinkRun      = "run"
	LinkExternal = "external"
	LinkDecision = "decision"
)

// LinkKinds is the kinds of a link a local write takes; LinkDecision is
// not among them.
var LinkKinds = []string{LinkDelivery, LinkRun, LinkExternal}

// The kinds of a saved view.
const (
	ViewList    = "list"
	ViewBoard   = "board"
	ViewRoadmap = "roadmap"
)

// ViewKinds is the kinds of a saved view.
var ViewKinds = []string{ViewList, ViewBoard, ViewRoadmap}

// Groupings is what a saved view's list may be grouped by, "" for none: a
// board's columns are its statuses and a roadmap's its horizons whatever
// its grouping.
var Groupings = []string{"", "status", "priority", "horizon", "milestone", "owner"}

// The states of a milestone.
const (
	MilestoneOpen   = "open"
	MilestoneClosed = "closed"
)

// targetLayout is a milestone's target date: YYYY-MM-DD.
const targetLayout = "2006-01-02"

// Project is a project's row: its key (CND), chosen at creation and
// never changed; its name, its description (Markdown) and its folder;
// its tracker, native or a pointer at an external one by its URL; its
// close policy (CloseRequires); the number its next ticket takes and the
// range reserved for replication (Program item CS1: 0 and 0 here, the
// whole range this store's); ArchivedAt when it is archived, which
// refuses every write under it. Projects are archived, never deleted.
type Project struct {
	ID            string    `json:"id"`
	Key           string    `json:"key"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	Cwd           string    `json:"cwd"`
	Tracker       string    `json:"tracker"`
	TrackerURL    string    `json:"trackerUrl"`
	CloseRequires []string  `json:"closeRequires"`
	NextNumber    int64     `json:"nextNumber"`
	NumberFrom    int64     `json:"numberFrom"`
	NumberTo      int64     `json:"numberTo"`
	ArchivedAt    time.Time `json:"archivedAt,omitzero"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	Rev           int64     `json:"rev"`
	// Share is the project's share (docs/plans/sync-seams.md, OS-1b), absent
	// for none; HeldBy the rows from other machines held for a workspace's
	// project of this project's key, absent for none. The project's read
	// alone fills them.
	Share  *ProjectShare `json:"share,omitempty"`
	HeldBy *HeldBy       `json:"heldBy,omitempty"`
}

// ProjectShare is a project's share as its page shows it: its state
// (pending, completing, shared, dormant, refused), the words it was given,
// the numbers a share in progress reserved, and the workspace it is
// shared in.
type ProjectShare struct {
	State      string `json:"state"`
	Words      string `json:"words,omitempty"`
	ReservedTo int64  `json:"reservedTo,omitempty"`
	Shared     string `json:"shared,omitempty"`
}

// HeldBy is a project's key holding another machine's project back: the
// key, and how many of that project's rows wait for it.
type HeldBy struct {
	Key  string `json:"key"`
	Rows int    `json:"rows"`
}

// Ticket is a ticket's row and its two sets: its key (CND-12), never
// reassigned and kept by a delete; its title, description and
// acceptance criteria (Markdown); its status, priority (0 to
// MaxPriority) and horizon; its accountable owner (a person's name, or
// ""), apart from its assignees (person:<name> or agent:<catalog id>);
// its parent and milestone (ids of its project's rows, or ""); the
// acceptance recorded for its owner against its criteria as they stood
// (AcceptTicket); its source (native; Program item IN1a adds its own
// and fills the four columns it reserves); when it was closed and
// deleted (a tombstone, whose references stay, inactive, until its
// undelete).
// Labels are the ids of its live labels.
type Ticket struct {
	ID               string          `json:"id"`
	ProjectID        string          `json:"projectId"`
	Number           int64           `json:"number"`
	Key              string          `json:"key"`
	Title            string          `json:"title"`
	Description      string          `json:"description"`
	Acceptance       string          `json:"acceptance"`
	Status           string          `json:"status"`
	Priority         int             `json:"priority"`
	Horizon          string          `json:"horizon"`
	Owner            string          `json:"owner"`
	ParentID         string          `json:"parentId"`
	MilestoneID      string          `json:"milestoneId"`
	AcceptedAt       time.Time       `json:"acceptedAt,omitzero"`
	AcceptedBy       string          `json:"acceptedBy,omitempty"`
	AcceptedFor      string          `json:"acceptedFor,omitempty"`
	AcceptedCriteria string          `json:"acceptedCriteria,omitempty"`
	AcceptedNote     string          `json:"acceptedNote,omitempty"`
	Source           string          `json:"source"`
	ExternalID       string          `json:"externalId,omitempty"`
	ExternalURL      string          `json:"externalUrl,omitempty"`
	ExternalSnapshot json.RawMessage `json:"externalSnapshot,omitempty"`
	Authority        json.RawMessage `json:"authority,omitempty"`
	ClosedOn         json.RawMessage `json:"closedOn,omitempty"`
	CreatedAt        time.Time       `json:"createdAt"`
	CreatedBy        string          `json:"createdBy"`
	UpdatedAt        time.Time       `json:"updatedAt"`
	ClosedAt         time.Time       `json:"closedAt,omitzero"`
	DeletedAt        time.Time       `json:"deletedAt,omitzero"`
	Rev              int64           `json:"rev"`
	Assignees        []string        `json:"assignees"`
	Labels           []string        `json:"labels"`
}

// Label is a label's row: a name unique among its project's live labels
// on a local write, and a colour, one of the names the UI maps to the
// brand's status scales.
type Label struct {
	ID        string    `json:"id"`
	ProjectID string    `json:"projectId"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	CreatedAt time.Time `json:"createdAt"`
	DeletedAt time.Time `json:"deletedAt,omitzero"`
	Rev       int64     `json:"rev"`
}

// Milestone is a milestone's row: a target date (YYYY-MM-DD) or none,
// open or closed.
type Milestone struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"projectId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Target      string    `json:"target"`
	State       string    `json:"state"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	DeletedAt   time.Time `json:"deletedAt,omitzero"`
	Rev         int64     `json:"rev"`
}

// Relation is a relation between two tickets of one project: From blocks
// To, or the two relate.
type Relation struct {
	ID        string    `json:"id"`
	FromID    string    `json:"fromId"`
	ToID      string    `json:"toId"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
	DeletedAt time.Time `json:"deletedAt,omitzero"`
}

// Comment is a comment's row: its author an actor, By the display name;
// N its 1-based place among its ticket's comments by (created_at,
// author, id), derived at read and never stored.
type Comment struct {
	ID        string    `json:"id"`
	TicketID  string    `json:"ticketId"`
	N         int       `json:"n"`
	Author    string    `json:"author"`
	By        string    `json:"by"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
	EditedAt  time.Time `json:"editedAt,omitzero"`
	DeletedAt time.Time `json:"deletedAt,omitzero"`
	Rev       int64     `json:"rev"`
}

// Attachment is an attachment's row: its content is the file named by
// its hash beside the database.
type Attachment struct {
	ID          string    `json:"id"`
	TicketID    string    `json:"ticketId"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256"`
	ContentType string    `json:"contentType"`
	CreatedAt   time.Time `json:"createdAt"`
	CreatedBy   string    `json:"createdBy"`
	DeletedAt   time.Time `json:"deletedAt,omitzero"`
}

// Link is a link of a ticket's: a delivery (a merged pull request's or a
// release's URL), a run, or an external reference; Ref its identity (a
// run's id, a pull request's number, else its URL). As JSON, a live
// link is what its add's change row records:
// {id, kind, ref, url, note, createdAt, createdBy}, the add's value
// carrying the operation's fingerprint beside it (linkAdded).
//
// From version 2 a link's row also keeps the fingerprint of the operation
// that added it (the request's content, which its add's value carries
// too, so a resend whose receipt is pruned is still checked: Replay), and
// a delivery link its candidate and that candidate's verification
// receipt, both empty on every other link and on every version 1 row.
// The fingerprint is not part of a link as read.
type Link struct {
	ID          string          `json:"id"`
	TicketID    string          `json:"-"`
	Kind        string          `json:"kind"`
	Ref         string          `json:"ref"`
	URL         string          `json:"url"`
	Note        string          `json:"note"`
	Candidate   string          `json:"candidate,omitempty"`
	Verified    json.RawMessage `json:"verified,omitempty"`
	CreatedAt   time.Time       `json:"createdAt"`
	CreatedBy   string          `json:"createdBy"`
	DeletedAt   time.Time       `json:"deletedAt,omitzero"`
	Fingerprint string          `json:"-"`
}

// View is a saved view: a list, board or roadmap, its query the filter,
// sort and grouping as JSON; ProjectID "" for every project.
type View struct {
	ID        string          `json:"id"`
	ProjectID string          `json:"projectId"`
	Name      string          `json:"name"`
	Kind      string          `json:"kind"`
	Query     json.RawMessage `json:"query"`
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	DeletedAt time.Time       `json:"deletedAt,omitzero"`
	Rev       int64           `json:"rev"`
}

// The states of a plan revision: proposed when made; approved by the
// operator, which supersedes the ticket's other approved revision;
// superseded by another's approval; withdrawn. Any state but withdrawn
// may be withdrawn, a superseded or a stale approved one approved again,
// and nothing else (plans.go).
const (
	PlanProposed   = "proposed"
	PlanApproved   = "approved"
	PlanSuperseded = "superseded"
	PlanWithdrawn  = "withdrawn"
)

// PlanStates is a revision's states in their order.
var PlanStates = []string{PlanProposed, PlanApproved, PlanSuperseded, PlanWithdrawn}

// The kinds of a decision a revision names: an approval a person gives
// before the tasks that wait on it, a clarification a person answers, or
// an assignment, work a person does by hand before the tasks it names,
// answered Done or Not done (docs/plans/decisions.md, HM1).
const (
	DecisionApproval      = "approval"
	DecisionClarification = "clarification"
	DecisionAssignment    = "assignment"
)

// The two kinds of label a decision's For names a person by: a
// responsibility of the revision's crew (role:architecture) or a person of
// it (person:nate). The store checks the shape only: internal/api resolves
// the label in the revision's crew (crew.Holder), the one list of the
// responsibilities.
const (
	DecisionForRole   = "role:"
	DecisionForPerson = "person:"
)

// The kinds of the git object a reference names at a revision's base.
const (
	ObjectBlob = "blob"
	ObjectTree = "tree"
)

// The remedies of a stale approval (PlanStale): approve the revision
// again, for an edit of the ticket's intent, which the approval records;
// revise it, for what the immutable body records (a handed-over comment
// edited or gone, an agent resolved otherwise), which only a new revision
// can cover.
const (
	RemedyApprove = "approve"
	RemedyRevise  = "revise"
)

// PlanRequest is what plan.propose was sent: the saved crew's id, or Ready
// for the crew the server makes (never both; omitted when absent), the
// base as given (a branch, HEAD, a commit, or empty for HEAD), the
// revision it is based on (an id of the ticket's, or empty), the source
// references as given, the attachments and comments to hand over (ids of
// the ticket's), the constraints, the decisions, a note, and what it
// hands over of the ticket's source (the steps to reproduce by their pin
// and the evidence links, PlanSource; omitted when nothing, so an older
// request's fingerprint is unchanged). Its JSON is the operation's
// content (its fingerprint), so a resend is checked against what was
// sent and never against the body built from it, which the saved crew or
// HEAD moving since would change.
type PlanRequest struct {
	Crew        string                 `json:"crew"`
	Base        string                 `json:"base,omitempty"`
	BasedOn     string                 `json:"basedOn,omitempty"`
	References  []PlanReferenceRequest `json:"references,omitempty"`
	Attachments []string               `json:"attachments,omitempty"`
	Comments    []string               `json:"comments,omitempty"`
	Constraints string                 `json:"constraints,omitempty"`
	Decisions   []PlanDecision         `json:"decisions,omitempty"`
	Note        string                 `json:"note,omitempty"`
	Source      *PlanSource            `json:"source,omitempty"`
	Ready       *PlanReady             `json:"ready,omitempty"`
}

// PlanReady asks for the ready-made crew (#1333) in place of a saved one: a
// builder with one work task and a checker with the review of it. An agent
// left out is the server's to pick, or the one of the revision it is based
// on. Setup, Builds and Checks are the plan's, for what the project's own
// manifest has not: Builds say whether the work builds at all, and run before
// its check begins (crew.Check.Builds). Files are those that the project needs
// and git does not keep, by their paths in its folder, and CI is what is left to
// the project's own CI of its tests, in words (crew.Crew.Files and CI). Based on a
// revision and with none of them, it is that revision's crew with these agents.
// FirstCommit has the operator's press make the first commit of a folder that has none,
// which its page said: no part of the plan.
type PlanReady struct {
	Builder string      `json:"builder,omitempty"`
	Checker string      `json:"checker,omitempty"`
	Setup   []PlanCheck `json:"setup,omitempty"`
	Builds  []PlanCheck `json:"builds,omitempty"`
	Checks  []PlanCheck `json:"checks,omitempty"`
	Files   []string    `json:"files,omitempty"`
	CI      []string    `json:"ci,omitempty"`

	FirstCommit bool `json:"firstCommit,omitempty"`
}

// Fresh reports whether r asks for a crew made anew, not for other agents alone: one of its
// lists is given, if only to say that there is none of it.
func (r PlanReady) Fresh() bool {
	return r.Setup != nil || r.Builds != nil || r.Checks != nil || r.Files != nil || r.CI != nil
}

// PlanCheck is a command of a PlanReady, as a crew's check is: an argv
// array, never a shell line.
type PlanCheck struct {
	ID             string   `json:"id"`
	Argv           []string `json:"argv"`
	TimeoutSeconds int      `json:"timeoutSeconds,omitempty"`
}

// PlanSource is a revision's choice of the ticket's source, in its body:
// Repro, when the steps to reproduce are handed over, pins the linked
// item's identity and the steps' SHA-256 (the snapshot's reproSha256) at
// the proposal, so the approval covers the very text handed over;
// Evidence the links' ids. A body that hands over neither has none.
type PlanSource struct {
	Repro    *PlanRepro `json:"repro"`
	Evidence []string   `json:"evidence"`
}

// PlanRepro is the steps to reproduce a revision hands over: the linked
// item's identity and the steps' SHA-256 when it was proposed.
type PlanRepro struct {
	Identity string `json:"identity"`
	SHA256   string `json:"sha256"`
}

// PlanReferenceRequest is a source reference as a proposal names it: a
// path relative to the crew's working directory and an optional line
// range and note, which the API resolves at the base (PlanReference).
type PlanReferenceRequest struct {
	Path  string `json:"path"`
	Start int    `json:"start,omitempty"`
	End   int    `json:"end,omitempty"`
	Note  string `json:"note,omitempty"`
}

// PlanBody is a plan revision's body, immutable once made and named by
// its digest, the SHA-256 of its JSON as stored: the base (a full commit
// id of the crew's working directory); the saved crew as the crew store
// keeps it, its working directory and its yolo choice set as the launch
// will make them (JSON the store keeps as it is, reading only its id, its
// name, its updatedAt and its tasks' ids); one entry per agent its
// members name, as the catalog resolved it; a file-form project
// manifest's blob and manifest; the references resolved at the base; the
// attachments and comments handed over, each comment with the SHA-256 of
// its body, which the store sets from the comment's row; the
// constraints; the decisions a person will make; a note; what it hands
// over of the ticket's source (Source, none when nothing); and what the
// operator had the ready-made crew run (Ready, none for any other revision),
// which holds for the project's later tickets once it is approved (LastReady).
// The API builds it from the request; the store checks every part's shape and
// bound, then the whole (MaxPlanBody).
type PlanBody struct {
	Base         string            `json:"base"`
	Crew         json.RawMessage   `json:"crew"`
	Agents       []PlanAgent       `json:"agents"`
	ManifestFile *PlanManifestFile `json:"manifestFile,omitempty"`
	References   []PlanReference   `json:"references"`
	Attachments  []string          `json:"attachments"`
	Comments     []PlanComment     `json:"comments"`
	Constraints  string            `json:"constraints"`
	Decisions    []PlanDecision    `json:"decisions"`
	Note         string            `json:"note"`
	Source       *PlanSource       `json:"source,omitempty"`
	Ready        *PlanReady        `json:"ready,omitempty"`
}

// PlanAgent is an agent a revision's crew names, as the catalog resolved
// it when the revision was made: the command as the catalog gives it, its
// session recipe's start arguments ({id} unexpanded), its yolo recipe's
// arguments when the revision's yolo choice is on (else none), the names
// of the environment the session gets from the entry and the SHA-256 of
// those names and values together (never a value), and SHA256, the
// selection's identity, which a launch and every attempt compare (the
// API's agentSelection).
type PlanAgent struct {
	ID        string   `json:"id"`
	Command   []string `json:"command"`
	StartArgs []string `json:"startArgs"`
	YoloArgs  []string `json:"yoloArgs"`
	EnvNames  []string `json:"envNames"`
	EnvSHA256 string   `json:"envSha256"`
	SHA256    string   `json:"sha256"`
}

// PlanManifestFile is a file-form project manifest at a revision's base:
// its path, its blob, and the manifest as the engine reads it from that
// blob, at most MaxManifestFile as encoded.
type PlanManifestFile struct {
	Path     string          `json:"path"`
	Blob     string          `json:"blob"`
	Manifest json.RawMessage `json:"manifest"`
}

// PlanReference is a source reference resolved at a revision's base: its
// path (relative, cleaned, never leaving the directory), an optional line
// range (Start 1 or more, End at least Start; 0 for none), a note, and
// the git object the path names at the base with its kind (ObjectBlob,
// ObjectTree).
type PlanReference struct {
	Path   string `json:"path"`
	Start  int    `json:"start,omitempty"`
	End    int    `json:"end,omitempty"`
	Note   string `json:"note,omitempty"`
	Object string `json:"object"`
	Kind   string `json:"kind"`
}

// PlanComment is a comment a revision hands over: its id and the SHA-256
// of its body when the revision was made.
type PlanComment struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

// PlanDecision is a decision a person will make: an id of a task id's
// shape, the question, its kind (DecisionApproval, DecisionClarification,
// DecisionAssignment), the tasks of the crew that wait on it, and whom it
// is for (For: role:<responsibility> or person:<name>, empty for the
// operator alone; omitted when empty, so an older body's digest is
// unchanged). A launch's run holds the tasks until the operator answers it
// (Program item DR1), for whom For names (HM1).
type PlanDecision struct {
	ID       string   `json:"id"`
	Question string   `json:"question"`
	Kind     string   `json:"kind"`
	Before   []string `json:"before"`
	For      string   `json:"for,omitempty"`
}

// PlanSummary is a plan revision as a list shows it, never with its body:
// its row, and N, its 1-based place among its ticket's revisions by
// (created_at, id), derived at read and never stored, as a comment's
// number is; Stale, for an approved revision whose approval no longer
// holds, says why and its remedy.
type PlanSummary struct {
	ID             string     `json:"id"`
	TicketID       string     `json:"ticketId"`
	N              int        `json:"n"`
	BasedOn        string     `json:"basedOn,omitempty"`
	CrewID         string     `json:"crewId"`
	CrewName       string     `json:"crewName"`
	CrewUpdatedAt  time.Time  `json:"crewUpdatedAt,omitzero"`
	Base           string     `json:"base"`
	Digest         string     `json:"digest"`
	Bytes          int64      `json:"bytes"`
	State          string     `json:"state"`
	ApprovedAt     time.Time  `json:"approvedAt,omitzero"`
	ApprovedBy     string     `json:"approvedBy,omitempty"`
	ApprovedNote   string     `json:"approvedNote,omitempty"`
	ApprovedRev    int64      `json:"approvedRev,omitempty"`
	ApprovedIntent string     `json:"approvedIntent,omitempty"`
	WithdrawnAt    time.Time  `json:"withdrawnAt,omitzero"`
	WithdrawnBy    string     `json:"withdrawnBy,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	CreatedBy      string     `json:"createdBy"`
	Fingerprint    string     `json:"fingerprint"`
	Rev            int64      `json:"rev"`
	Stale          *PlanStale `json:"stale,omitempty"`
}

// PlanStale is why an approved revision's approval no longer holds, in
// words, and its remedy (RemedyApprove, RemedyRevise).
type PlanStale struct {
	Words  string `json:"words"`
	Remedy string `json:"remedy"`
}

// PlanView is a plan revision read whole: its summary and its body, as
// the bytes it is kept as.
type PlanView struct {
	PlanSummary
	// Body is the revision's body when this machine holds it; a revision
	// made on another machine is held as its view alone (BodyHere false,
	// View the view, planview.go), and Origin and ApprovedOrigin name the
	// machines that made it and last approved it, "" for this one
	// (docs/plans/sync-seams.md, OS-1a).
	Body           json.RawMessage `json:"body,omitempty"`
	BodyHere       bool            `json:"bodyHere"`
	View           json.RawMessage `json:"view,omitempty"`
	Origin         string          `json:"origin,omitempty"`
	ApprovedOrigin string          `json:"approvedOrigin,omitempty"`
}

// textKind is what a text field may hold beside its bound.
type textKind int

const (
	// kindName is a name or a title: no control character.
	kindName textKind = iota
	// kindMarkdown is Markdown: \n and \t, and no other control
	// character.
	kindMarkdown
	// kindText is text with no control character: a path, a reference,
	// a content type.
	kindText
	// kindURL is an http or https URL with a host name (a port alone is
	// none), and no control character.
	kindURL
	// kindFileName is a file's name: no '/', '\' or control character
	// (NUL among them), and neither "." nor "..".
	kindFileName
	// kindJSON is a JSON value.
	kindJSON
)

// textRule is a text field's rule: its bound, in characters or in
// bytes, whether it must hold something, and what it may hold.
type textRule struct {
	max      int
	chars    bool
	required bool
	kind     textKind
}

// fieldRules is every text field's rule, by entity and column: the
// schema table's bounds and shapes. op.actor and op.by are an
// operation's actor and its display name.
var fieldRules = map[string]textRule{
	"project.name":            {max: MaxProjectName, chars: true, required: true, kind: kindName},
	"project.description":     {max: MaxProjectDescription, kind: kindMarkdown},
	"project.cwd":             {max: MaxCwd, kind: kindText},
	"project.tracker_url":     {max: MaxTrackerURL, kind: kindURL},
	"person.name":             {max: MaxPersonName, chars: true, required: true, kind: kindName},
	"ticket.title":            {max: MaxTicketTitle, chars: true, required: true, kind: kindName},
	"ticket.description":      {max: MaxTicketDescription, kind: kindMarkdown},
	"ticket.acceptance":       {max: MaxAcceptance, kind: kindMarkdown},
	"ticket.accepted_note":    {max: MaxAcceptedNote, chars: true, kind: kindMarkdown},
	"label.name":              {max: MaxLabelName, chars: true, required: true, kind: kindName},
	"milestone.name":          {max: MaxMilestoneName, chars: true, required: true, kind: kindName},
	"milestone.description":   {max: MaxMilestoneDescription, kind: kindMarkdown},
	"comment.body":            {max: MaxCommentBody, required: true, kind: kindMarkdown},
	"attachment.name":         {max: MaxAttachmentName, required: true, kind: kindFileName},
	"attachment.content_type": {max: MaxContentType, kind: kindText},
	"link.ref":                {max: MaxLinkRef, kind: kindText},
	"link.url":                {max: MaxLinkURL, kind: kindURL},
	"link.note":               {max: MaxLinkNote, chars: true, kind: kindMarkdown},
	"view.name":               {max: MaxViewName, chars: true, required: true, kind: kindName},
	"view.query":              {max: MaxViewQuery, required: true, kind: kindJSON},
	"plan.approved_note":      {max: MaxApprovedNote, chars: true, kind: kindMarkdown},
	"plan.crew_name":          {max: MaxCrewName, chars: true, required: true, kind: kindName},
	"plan.constraints":        {max: MaxPlanConstraints, kind: kindMarkdown},
	"plan.note":               {max: MaxPlanNote, kind: kindMarkdown},
	"plan.reference_path":     {max: MaxReferencePath, required: true, kind: kindText},
	"plan.reference_note":     {max: MaxReferenceNote, chars: true, kind: kindName},
	"plan.decision_question":  {max: MaxDecisionQuestion, chars: true, required: true, kind: kindName},
	"launch.label":            {max: MaxLaunchLabel, chars: true, required: true, kind: kindName},
	"launch.why":              {max: MaxLaunchWhy, chars: true, required: true, kind: kindMarkdown},
	"launch.agent_version":    {max: MaxLaunchAgentVersion, kind: kindName},
	"review.summary":          {max: MaxReviewSummary, chars: true, kind: kindMarkdown},
	"review.why":              {max: MaxReviewWhy, chars: true, required: true, kind: kindMarkdown},
	"finding.message":         {max: MaxFindingMessage, chars: true, kind: kindMarkdown},
	"finding.resolution":      {max: MaxFindingResolution, chars: true, kind: kindMarkdown},
	"finding.path":            {max: MaxFindingPath, required: true, kind: kindText},
	"finding.line":            {max: MaxAnchorLine, kind: kindMarkdown},
	"finding.quote":           {max: MaxCheckExcerpt, kind: kindMarkdown},
	"mark.note":               {max: MaxMarkNote, chars: true, kind: kindMarkdown},
	"mark.located":            {max: MaxMarkLocated, kind: kindJSON},
	"capture.url":             {max: MaxCaptureURL, required: true, kind: kindURL},
	"capture.title":           {max: MaxCaptureTitle, chars: true, kind: kindName},
	"capture.user_agent":      {max: MaxUserAgent, kind: kindText},
	"capture.image_why":       {max: MaxImageWhy, chars: true, kind: kindName},
	"capture.changed_path":    {max: MaxChangedPathsBytes, required: true, kind: kindText},
	"annotation.note":         {max: MaxAnnotationNote, chars: true, kind: kindMarkdown},
	"element.name":            {max: MaxElementName, kind: kindMarkdown},
	"element.text":            {max: MaxElementText, kind: kindMarkdown},
	"element.selector":        {max: MaxSelector, kind: kindText},
	"element.attribute_name":  {max: MaxAttributeName, required: true, kind: kindText},
	"element.attribute_value": {max: MaxAttributeValue, kind: kindMarkdown},
	"element.html":            {max: MaxElementHTML, kind: kindMarkdown},
	"element.neighbourhood":   {max: MaxNeighbourhood, kind: kindMarkdown},
	"element.style_value":     {max: MaxStyleValue, kind: kindText},
	"element.word":            {max: MaxElementWord, kind: kindText},
	"element.hint_file":       {max: MaxHintFile, kind: kindText},
	"element.hint_component":  {max: MaxHintComponent, kind: kindText},
	"send.request":            {max: MaxSendRequest, required: true, kind: kindJSON},
	"send.target":             {max: MaxSendTarget, required: true, kind: kindText},
	"send.why":                {max: MaxSendWhy, chars: true, required: true, kind: kindMarkdown},
	"op.by":                   {max: MaxByName, chars: true, kind: kindName},
	"op.actor":                {max: MaxActor, required: true, kind: kindName},
}

// checkField checks s, a value of the field key names (entity.column),
// by its rule in fieldRules, the words naming it as label: a shape wrong
// is invalid, past the bound is bound. A key with no rule is the code's
// error, not a refusal.
func checkField(key, label, s string) error {
	r, ok := fieldRules[key]
	if !ok {
		return fmt.Errorf("dispatch: no rule for the field %s", key)
	}
	return r.check(label, s)
}

// check is s by the rule.
func (r textRule) check(label, s string) error {
	if s == "" {
		if r.required {
			return refuse(RefusalInvalid, "%s is empty", label)
		}
		return nil
	}
	if !r.chars && len(s) > r.max {
		return refuse(RefusalBound, "%s is more than %d bytes", label, r.max)
	}
	if !utf8.ValidString(s) {
		return refuse(RefusalInvalid, "%s is not valid UTF-8", label)
	}
	if r.chars && utf8.RuneCountInString(s) > r.max {
		return refuse(RefusalBound, "%s is more than %d characters", label, r.max)
	}
	if r.kind != kindJSON {
		for _, c := range s {
			if unicode.IsControl(c) && (r.kind != kindMarkdown || (c != '\n' && c != '\t')) {
				return refuse(RefusalInvalid, "%s holds a control character", label)
			}
		}
	}
	switch r.kind {
	case kindURL:
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return refuse(RefusalInvalid, "%s is not an http or https URL", label)
		}
	case kindFileName:
		if s == "." || s == ".." || strings.ContainsAny(s, `/\`) {
			return refuse(RefusalInvalid, "%s is not a file's name", label)
		}
	case kindJSON:
		if !json.Valid([]byte(s)) {
			return refuse(RefusalInvalid, "%s is not JSON", label)
		}
	}
	return nil
}

// checkCount refuses a set or a table that a local write would leave
// past its bound, n being what the write leaves; a write that only
// removes is never refused by it (its caller checks only an add).
func checkCount(what string, n, max int) error {
	if n > max {
		return refuse(RefusalBound, "at most %d %s; this would make %d", max, what, n)
	}
	return nil
}

// checkStatus checks a ticket's status.
func checkStatus(status string) error {
	if !slices.Contains(Statuses, status) {
		return refuse(RefusalInvalid, "the status %q is none of %s", status, strings.Join(Statuses, ", "))
	}
	return nil
}

// checkPriority checks a ticket's priority.
func checkPriority(p int) error {
	if p < 0 || p > MaxPriority {
		return refuse(RefusalInvalid, "the priority %d is not 0 to %d", p, MaxPriority)
	}
	return nil
}

// checkHorizon checks a ticket's horizon.
func checkHorizon(h string) error {
	if !slices.Contains(Horizons, h) {
		return refuse(RefusalInvalid, "the horizon %q is none of now, next, later or empty", h)
	}
	return nil
}

// checkOwner checks a ticket's owner: a person's name, or "" for none.
// A name need not be in the directory: people are local labels until
// identity exists (decision D4).
func checkOwner(owner string) error {
	if owner == "" {
		return nil
	}
	return checkField("person.name", "the owner", owner)
}

// agentIDPattern is a catalog agent's id, the shape internal/catalog's
// ValidID takes (the store imports nothing of the application's).
var agentIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// The prefixes of an assignee's actor.
const (
	actorPerson = "person:"
	actorAgent  = "agent:"
)

// checkAssignee checks an assignee: person:<name>, the name a person's
// is, or agent:<catalog id>.
func checkAssignee(actor string) error {
	if name, ok := strings.CutPrefix(actor, actorPerson); ok {
		return checkField("person.name", "an assignee's name", name)
	}
	if id, ok := strings.CutPrefix(actor, actorAgent); ok && agentIDPattern.MatchString(id) {
		return nil
	}
	return refuse(RefusalInvalid, "an assignee is person:<name> or agent:<catalog id>, not %q", actor)
}

// checkColor checks a label's colour: one of LabelColors.
func checkColor(color string) error {
	if !slices.Contains(LabelColors, color) {
		return refuse(RefusalInvalid, "the colour %q is none of %s", color, strings.Join(LabelColors, ", "))
	}
	return nil
}

// checkTarget checks a milestone's target: a date as YYYY-MM-DD, or ""
// for none.
func checkTarget(target string) error {
	if target == "" {
		return nil
	}
	if _, err := time.Parse(targetLayout, target); err != nil {
		return refuse(RefusalInvalid, "the target %q is not a date as YYYY-MM-DD", target)
	}
	return nil
}

// checkMilestoneState checks a milestone's state: open or closed.
func checkMilestoneState(state string) error {
	if state != MilestoneOpen && state != MilestoneClosed {
		return refuse(RefusalInvalid, "the state %q is neither open nor closed", state)
	}
	return nil
}

// checkTracker checks a project's tracker and its URL together: a native
// project has no URL, an external one an http or https URL.
func checkTracker(tracker, trackerURL string) error {
	switch tracker {
	case TrackerNative:
		if trackerURL != "" {
			return refuse(RefusalInvalid, "a native project has no tracker URL")
		}
		return nil
	case TrackerExternal:
		if trackerURL == "" {
			return refuse(RefusalInvalid, "an external project names its tracker's URL")
		}
		return checkField("project.tracker_url", "the tracker URL", trackerURL)
	}
	return refuse(RefusalInvalid, "the tracker %q is neither native nor external", tracker)
}

// closePolicy checks a close policy and gives it in CloseRequirements'
// order: acceptance, delivery, verified and merged, each at most once.
func closePolicy(requires []string) ([]string, error) {
	out := []string{}
	for _, want := range CloseRequirements {
		n := 0
		for _, r := range requires {
			if r == want {
				n++
			}
		}
		if n > 1 {
			return nil, refuse(RefusalInvalid, "the close policy names %s twice", want)
		}
		if n == 1 {
			out = append(out, want)
		}
	}
	for _, r := range requires {
		if !slices.Contains(offeredRequirements, r) {
			return nil, refuse(RefusalInvalid, "the close policy's %q is none of acceptance, delivery, verified and merged", r)
		}
	}
	return out, nil
}

// closePolicyValue checks a close policy (closePolicy) and gives it as
// its column and its change rows hold it: a JSON array in
// CloseRequirements' order.
func closePolicyValue(requires []string) (string, error) {
	policy, err := closePolicy(requires)
	if err != nil {
		return "", err
	}
	return encodeValue(policy)
}

// defaultClosePolicy is a new project's close policy when none is given
// (Owner decisions, 6): the owner's acceptance for a native project,
// nothing for an external one, whose tracker decides.
func defaultClosePolicy(tracker string) []string {
	if tracker == TrackerExternal {
		return []string{}
	}
	return []string{RequireAcceptance}
}

// encodeValue is v as a structured change value: JSON with HTML escaping
// off, so a '<', '>' or '&' stays one byte (encoding/json's default
// writes six), each character at most doubled but U+2028 and U+2029,
// which encoding/json writes as six bytes whatever SetEscapeHTML says:
// the escaping a structured value's bound is measured at.
func encodeValue(v any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// stampLayout is a time as the store writes it: RFC 3339 in UTC with
// nine fractional digits always, so that stamps order as text (RFC3339Nano
// drops trailing zeros, and ".5Z" would sort after ".50000001Z").
const stampLayout = "2006-01-02T15:04:05.000000000Z"

// stamp is t as the store writes it; the zero time is "".
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(stampLayout)
}

// unstamp reads a stamp back; "" and anything unreadable are the zero
// time.
func unstamp(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }
