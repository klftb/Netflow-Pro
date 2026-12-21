package system

import "testing"

func TestParseDiskUsagePct(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want int
	}{
		{
			name: "93_percent",
			out:  "Filesystem      Size  Used Avail Use% Mounted on\n/dev/sda1       100G   93G    7G  93% /\n",
			want: 93,
		},
		{
			name: "87_percent",
			out:  "Filesystem      Size  Used Avail Use% Mounted on\n/dev/sda1       100G   87G   13G  87% /\n",
			want: 87,
		},
		{
			name: "100_percent",
			out:  "Filesystem      Size  Used Avail Use% Mounted on\n/dev/sda1       100G  100G    0G 100% /\n",
			want: 100,
		},
		{
			name: "empty",
			out:  "",
			want: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseDiskUsagePct(tc.out); got != tc.want {
				t.Fatalf("parseDiskUsagePct() = %d, want %d", got, tc.want)
			}
		})
	}
}
