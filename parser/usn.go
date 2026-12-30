package parser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"
)

// Parse USN records
// https://docs.microsoft.com/en-us/windows/win32/api/winioctl/ns-winioctl-usn_record_v2

type USN_RECORD struct {
	*USN_RECORD_V2
	context *NTFSContext
}

func (self *USN_RECORD) DebugString() string {
	result := self.USN_RECORD_V2.DebugString()
	result += fmt.Sprintf("  Filename: %v\n", self.Filename())
	return result
}

func (self *USN_RECORD) Filename() string {
	return ParseUTF16String(self.Reader,
		self.Offset+int64(self.FileNameOffset()),
		CapInt64(int64(self.FileNameLength()), MAX_FILENAME_LENGTH))
}

// Validate checks that the record looks like a USN_RECORD_V2. A
// record read at the wrong offset (e.g. one byte into a real record)
// usually has a non zero Usn and RecordLength, so those alone are not
// enough to tell a real record from garbage.
func (self *USN_RECORD) Validate() bool {
	length := int64(self.RecordLength())
	name_offset := int64(self.FileNameOffset())
	name_length := int64(self.FileNameLength())

	// The Usn itself is not checked: the first record of a new
	// journal has Usn 0.
	return self.MajorVersion() == 2 && self.MinorVersion() == 0 &&
		// Records are 64-bit aligned and no longer than
		// MAX_USN_RECORD_LENGTH.
		length >= USN_RECORD_V2_MIN_LENGTH &&
		length <= MAX_USN_RECORD_LENGTH && length%8 == 0 &&
		// The name follows the fixed header and fits in the record.
		name_offset == USN_RECORD_V2_NAME_OFFSET &&
		name_length%2 == 0 &&
		name_offset+name_length <= length
}

func (self *USN_RECORD) Next(max_offset int64) *USN_RECORD {
	length := int64(self.RecordLength())

	// Record length should be reasonable and 64 bit aligned.
	if length > 0 && length <= MAX_USN_RECORD_LENGTH &&
		(self.Offset+length)%8 == 0 {

		result := NewUSN_RECORD(self.context, self.Reader, self.Offset+length)
		// Only return if the record is valid
		if result.Validate() {
			return result
		}
	} else {
		// Defensive: records from findUSNRecord() always have a
		// sane length, but do not trust the length of a record
		// built elsewhere: it may point
		// far past the end of the run, which would drop every
		// record that follows it.
		length = 8
	}

	// Sometimes there is a sequence of null bytes after a record
	// and before the next record (e.g. padding to the end of a
	// page). If the next record is not immediately after the
	// previous record we scan ahead a bit to try to find it.
	return findUSNRecord(self.context, self.Reader, self.Offset+length, max_offset)
}

// findUSNRecord returns the first valid record at or after offset and
// before max_offset. Records are 64 bit aligned, so only 8 byte
// aligned offsets are tried: a record whose RecordLength is a multiple
// of 256 starts with a zero byte, and trying the first non zero byte
// would instead parse a record one byte into it.
func findUSNRecord(ntfs_ctx *NTFSContext, reader io.ReaderAt,
	offset, max_offset int64) *USN_RECORD {
	offset = (offset + 7) &^ 7

	for offset < max_offset {
		data := make([]byte, CapInt64(max_offset-offset, MAX_USN_RECORD_SCAN_SIZE))

		n, err := reader.ReadAt(data, offset)
		if n < 8 || (err != nil && !errors.Is(err, io.EOF)) {
			return nil
		}

		for i := 0; i+8 <= n; i += 8 {
			// Quick check for MajorVersion 2, MinorVersion 0 before
			// parsing the record.
			if data[i+4] != 2 || data[i+5] != 0 ||
				data[i+6] != 0 || data[i+7] != 0 {
				continue
			}

			result := NewUSN_RECORD(ntfs_ctx, reader, offset+int64(i))
			if result.Validate() {
				return result
			}
		}

		offset += int64(n) &^ 7
	}

	return nil
}

func (self *USN_RECORD) Links() []string {
	return self._Links(DefaultMaxLinks)
}

func (self *USN_RECORD) _Links(depth int) []string {
	if self.context.GetOptions().DisableFullPathResolution {
		return []string{self.Filename()}
	}

	// Since this record could have meant a file deletion event
	// then resolving the actual MFT entry to a full path is less
	// reliable. It is more reliable to resolve the parent path,
	// and then add the USN record name to it.
	parent_mft_id := self.USN_RECORD_V2.ParentFileReferenceNumberID()
	parent_mft_sequence := uint16(
		self.USN_RECORD_V2.ParentFileReferenceNumberSequence())

	// Make sure the parent has the correct sequence to prevent
	// nonsensical paths.
	parent_mft_entry, err := self.context.mft_summary_cache.GetSummary(
		parent_mft_id, parent_mft_sequence)
	if err != nil {
		return []string{fmt.Sprintf("<Err>\\<Parent %v Error %v>\\%v",
			parent_mft_id, err, self.Filename())}
	}

	if uint64(parent_mft_entry.Sequence) != uint64(parent_mft_sequence) {
		return []string{fmt.Sprintf("<Err>\\<Parent %v-%v need %v>\\%v",
			parent_mft_id, parent_mft_entry.Sequence, parent_mft_sequence,
			self.Filename())}
	}

	components := self.context.full_path_resolver.GetHardLinks(
		uint64(parent_mft_id), parent_mft_sequence, DefaultMaxLinks)
	result := make([]string, 0, len(components))
	for _, l := range components {
		l = append(l, self.Filename())
		result = append(result, strings.Join(l, "\\"))
	}
	return result
}

// Resolve the file to a full path
func (self *USN_RECORD) FullPath() string {
	res := self._Links(1)
	if len(res) == 0 {
		return ""
	}
	return res[0]
}

func (self *USN_RECORD) Reason() []string {
	return self.USN_RECORD_V2.Reason().Values()
}

func (self *USN_RECORD) FileAttributes() []string {
	return self.USN_RECORD_V2.FileAttributes().Values()
}

func (self *USN_RECORD) SourceInfo() []string {
	return self.USN_RECORD_V2.SourceInfo().Values()
}

func NewUSN_RECORD(ntfs *NTFSContext, reader io.ReaderAt, offset int64) *USN_RECORD {
	return &USN_RECORD{
		USN_RECORD_V2: ntfs.Profile.USN_RECORD_V2(reader, offset),
		context:       ntfs,
	}
}

func getUSNStream(ntfs_ctx *NTFSContext) (mft_id int64, attr_id uint16, attr_name string, err error) {
	dir, err := ntfs_ctx.GetMFT(5)
	if err != nil {
		return 0, 0, "", err
	}

	// Open the USN file from the root of the filesystem.
	mft_entry, err := dir.Open(ntfs_ctx, "$Extend\\$UsnJrnl")
	if err != nil {
		return 0, 0, "", errors.New("Can not open path")
	}

	// Find the attribute we need.
	for _, attr := range mft_entry.EnumerateAttributes(ntfs_ctx) {
		name := attr.Name()
		if attr.Type().Value == ATTR_TYPE_DATA && name == "$J" {
			return int64(mft_entry.Record_number()),
				attr.Attribute_id(), name, nil
		}
	}
	return 0, 0, "", errors.New("Can not find $Extend\\$UsnJrnl:$J")
}

func OpenUSNStream(ntfs_ctx *NTFSContext) (RangeReaderAt, error) {
	mft_id, attr_id, attr_name, err := getUSNStream(ntfs_ctx)
	if err != nil {
		return nil, err
	}

	mft_entry, err := ntfs_ctx.GetMFT(mft_id)
	if err != nil {
		return nil, err
	}

	return OpenStream(ntfs_ctx, mft_entry, 128, attr_id, attr_name)
}

// Returns a channel which will send USN records on. We start parsing
// at the start of the file and continue until the end.
func ParseUSN(ctx context.Context,
	ntfs_ctx *NTFSContext,
	usn_stream RangeReaderAt,
	starting_offset int64) chan *USN_RECORD {

	output := make(chan *USN_RECORD)

	go func() {
		defer close(output)

		count := 0
		for _, rng := range usn_stream.Ranges() {
			if rng.IsSparse {
				continue
			}

			run_end := rng.Offset + rng.Length
			if starting_offset > run_end {
				count++
				continue
			}

			for record := findUSNRecord(ntfs_ctx, usn_stream, rng.Offset, run_end); record != nil; record = record.Next(run_end) {
				if record.Offset < starting_offset {
					continue
				}

				select {
				case <-ctx.Done():
					return

				case output <- record:
				}
			}
		}
	}()

	return output
}

// Find the last USN record of the file.
func getLastUSN(ctx context.Context, ntfs_ctx *NTFSContext) (record *USN_RECORD, err error) {
	mft_id, attr_id, attr_name, err := getUSNStream(ntfs_ctx)
	if err != nil {
		return nil, err
	}

	mft_entry, err := ntfs_ctx.GetMFT(mft_id)
	if err != nil {
		return nil, err
	}

	data, err := OpenStream(ntfs_ctx, mft_entry, 128, attr_id, attr_name)
	if err != nil {
		return nil, err
	}

	// Get the last range
	ranges := []Range{}
	for _, rng := range data.Ranges() {
		if !rng.IsSparse {
			ranges = append(ranges, rng)
		}
	}

	if len(ranges) == 0 {
		return nil, errors.New("No ranges found!")
	}

	last_range := ranges[len(ranges)-1]
	var result *USN_RECORD

	DebugPrint(DEBUG_USN, "Staring to parse USN in offset for seek %v\n", last_range.Offset)
	count := 0
	usn_stream, err := OpenUSNStream(ntfs_ctx)
	if err != nil {
		return nil, err
	}

	for record := range ParseUSN(
		ctx, ntfs_ctx, usn_stream, last_range.Offset) {
		result = record
		count++
	}
	DebugPrint(DEBUG_USN, "Parsed %v USN records\n", count)

	if result == nil {
		return nil, errors.New("No ranges found!")
	}
	return result, nil
}

func WatchUSN(ctx context.Context, ntfs_ctx *NTFSContext, period int) chan *USN_RECORD {
	output := make(chan *USN_RECORD)

	// Default 30 second watch frequency.
	if period == 0 {
		period = 30
	}

	go func() {
		defer close(output)

		start_offset := int64(0)

		for {
			// Purge the context on each iteration to make sure we
			// have fresh data.
			ntfs_ctx.Purge()

			usn, err := getLastUSN(ctx, ntfs_ctx)
			if err == nil && usn != nil {
				start_offset = usn.Offset
				break
			}

			// Keep waiting here until we are able to get the last USN entry.
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Duration(period) * time.Second):
			}
		}

		for {
			count := 0
			DebugPrint(DEBUG_USN, "Checking usn from %#08x\n", start_offset)

			// Purge all caching in the context before we read it so
			// we always get fresh data.
			ntfs_ctx.Purge()

			usn_stream, err := OpenUSNStream(ntfs_ctx)
			if err != nil {
				return
			}

			for record := range ParseUSN(
				ctx, ntfs_ctx, usn_stream, start_offset) {
				if record.Offset > start_offset {
					select {
					case <-ctx.Done():
						return

					case output <- record:
						count++
					}
					start_offset = record.Offset
				}

			}
			DebugPrint(DEBUG_USN, "Emitted %v events\n", count)

			select {
			case <-ctx.Done():
				return

			case <-time.After(time.Second * time.Duration(period)):
			}
		}
	}()

	return output
}

type USNCarvedRecord struct {
	*USN_RECORD
	DiskOffset int64
}

// CarveUSN carves USN_RECORD_V2 records from stream. "start" is an
// absolute offset into the stream and size is a LENGTH in bytes from it
// (previously the offset was ignored and size was treated as an absolute end).
// A record is reported when it begins in [start, start+size): an offset that
// lands inside a record skips that record (scanning continues at the next
// 8 byte aligned offset, so a partial record is never reported) and a record
// beginning before the end is reported whole even if it extends past it.
// DiskOffset is always the absolute offset in the stream.
func CarveUSN(ctx context.Context,
	ntfs_ctx *NTFSContext,
	stream io.ReaderAt,
	start int64,
	size int64) chan *USNCarvedRecord {
	output := make(chan *USNCarvedRecord)

	go func() {
		defer close(output)

		cluster_size := ntfs_ctx.ClusterSize
		if cluster_size <= 0 {
			cluster_size = 0x1000
		}

		// Overlap buffers in case an entry is split. The overlap
		// must hold the longest record.
		overlap := cluster_size
		if overlap < MAX_USN_RECORD_LENGTH {
			overlap = MAX_USN_RECORD_LENGTH
		}

		buffer_size := 1024 * overlap
		step := buffer_size - overlap

		buffer := make([]byte, buffer_size)

		now := time.Now()
		reporting_size := int64(512 * 1024 * 1024)

		if start < 0 {
			start = 0
		}
		if size <= 0 {
			return
		}
		end := start + size
		if end < start { // overflow
			end = math.MaxInt64
		}

		// USN_RECORD_V2 entries are 8 byte aligned in the stream and
		// the scan below is relative to i, so keep i aligned.
		first := (start + 7) &^ 7
		if first < start { // overflow
			return
		}

		for i := first; i < end; i += step {
			select {
			case <-ctx.Done():
				return
			default:
			}

			n, err := stream.ReadAt(buffer, i)
			if err != nil && err != io.EOF {
				ntfs_ctx.Log("CarveUSN: read error at offset %#x, stopping: %v", i, err)
				return
			}

			if n < 64 {
				return
			}

			buf_reader := bytes.NewReader(buffer[:n])

			// A record that starts in the overlap is read again
			// whole at the start of the next buffer, so leave it to
			// that buffer to avoid reporting it twice. Any record
			// that starts before the overlap is fully inside this
			// buffer.
			limit := int64(n) - 0x10
			if i+step < end && step < limit {
				limit = step
			}
			// never begin a record at or after the end.
			if end-i < limit {
				limit = end - i
			}

			// USN_RECORD_V2 entries are 64 bit aligned.
			for j := int64(0); j < limit; j += 8 {

				if (i+j)%reporting_size == 0 {
					ntfs_ctx.Log("Scanned %vMb in %v\n",
						int(i+j)/1024/1024, time.Now().Sub(now))
				}

				// MajorVersion must be 2 and MinorVersion 0. This is
				// a quick check that should eliminate most of the
				// false positives. We check more carefully below.
				if buffer[j+4] != '\x02' ||
					buffer[j+5] != '\x00' ||
					buffer[j+6] != '\x00' ||
					buffer[j+7] != '\x00' {
					continue
				}

				record, ok := testUSNEntry(ntfs_ctx, buf_reader, j)
				if !ok {
					continue
				}

				select {
				case <-ctx.Done():
					return

				case output <- &USNCarvedRecord{
					USN_RECORD: record,
					DiskOffset: j + i,
				}:
				}
			}
		}
	}()

	return output
}

var (
	year2020 = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	year2040 = time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)
)

func testUSNEntry(ntfs_ctx *NTFSContext,
	reader io.ReaderAt, offset int64) (*USN_RECORD, bool) {

	record := ntfs_ctx.Profile.USN_RECORD_V2(reader, offset)
	record_length := record.RecordLength()
	if record_length < USN_RECORD_V2_MIN_LENGTH ||
		record_length > MAX_USN_RECORD_LENGTH || record_length%8 != 0 {
		return nil, false
	}

	// FileNameLength is in bytes: a name of up to 255 UTF-16
	// characters follows the fixed header.
	name_offset := uint32(record.FileNameOffset())
	name_length := uint32(record.FileNameLength())
	if name_offset != USN_RECORD_V2_NAME_OFFSET ||
		name_length > 2*255 ||
		name_offset+name_length > record_length {
		return nil, false
	}

	// Check the the time is reasonable
	ts := record.TimeStamp()
	if ts.Before(year2020) || ts.After(year2040) {
		return nil, false
	}

	// Make a copy of the record to send to our caller.
	buf := make([]byte, record_length)
	n, err := record.Reader.ReadAt(buf, offset)
	if err != nil && err != io.EOF {
		return nil, false
	}

	buf_reader := bytes.NewReader(buf[:n])

	return &USN_RECORD{
		USN_RECORD_V2: record.Profile.USN_RECORD_V2(buf_reader, 0),
		context:       ntfs_ctx,
	}, true
}
