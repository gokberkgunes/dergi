package meta

import "testing"

func TestFindDOI(t *testing.T) {
	for in, want := range map[string]string{
		"doi:10.1146/annurev-fluid-120710-101048.":      "10.1146/annurev-fluid-120710-101048",
		"(see 10.1029/2007WR006489)":                    "10.1029/2007WR006489",
		"DOI: 10.1061/共ASCE兲0733-9429共2003兲129:11共847兲": "10.1061/(ASCE)0733-9429(2003)129:11(847)",
		"https://doi.org/10.1063/1.5095770, 2019":       "10.1063/1.5095770",
		"no doi here": "",
	} {
		if got := findDOI(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestAuthors(t *testing.T) {
	for in, want := range map[string]string{
		"Heidi M. Nepf":       "Heidi M. Nepf",
		"Nepf, Heidi":         "Nepf, Heidi",
		"A B, C D, E F":       "A B; C D; E F",
		"A B and C D":         "A B; C D",
		"Ghisalberti; Nepf; ": "Ghisalberti; Nepf",
	} {
		if got := authors(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestRealTitle(t *testing.T) {
	for in, want := range map[string]bool{
		"Mixing layers and coherent structures": true,
		"Microsoft Word - Thesis Final v3":      false,
		"paper.pdf":                             false,
		"untitled document here":                false,
		"PII":                                   false,
	} {
		if got := realTitle(in); got != want {
			t.Errorf("%q: got %v", in, got)
		}
	}
}

func TestOnPage(t *testing.T) {
	page := "Journal of Fluid Mech.\nMixing lay-\ners and coherent structures in vegetated\naquatic flows\nM. Ghisalberti"
	if !OnPage("Mixing Layers and Coherent Structures in Vegetated Aquatic Flows", page) {
		t.Error("title on page not found")
	}
	if OnPage("Turbulence in plant canopies", page) {
		t.Error("another title found")
	}
}

func TestUnshout(t *testing.T) {
	for in, want := range map[string]string{"BEAL": "Beal", "D. N.": "D. N.", "SAND-JENSEN": "Sand-Jensen",
		"O'CONNOR": "O'Connor", "McLeod": "McLeod", "van der Meer": "van der Meer", "J. C.": "J. C."} {
		if got := unshout(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}

func TestHeader(t *testing.T) {
	for in, want := range map[string]bool{
		"Journal of Fluid Mechanics":                   true,
		"Advances in Water Resources":                  true,
		"Springer is collaborating with JSTOR to keep": true,
		"Mixing layers and coherent structures":        false,
		"Flow and transport in regions with plants":    false,
	} {
		if got := header(in); got != want {
			t.Errorf("%q: got %v", in, got)
		}
	}
	if got := sentence("3D NUMERICAL SIMULATION OF FLOW"); got != "3d numerical simulation of flow" {
		t.Errorf("sentence: %q", got)
	}
	if got := sentence("Flow in DNS"); got != "Flow in DNS" {
		t.Errorf("sentence kept: %q", got)
	}
}

func TestLink(t *testing.T) {
	for in, want := range map[string]string{
		"10.1017/jfm.2023.156":                   "doi:10.1017/jfm.2023.156",
		"https://doi.org/10.1029/2007WR006489":   "doi:10.1029/2007WR006489",
		"doi: 10.1063/1.5095770.":                "doi:10.1063/1.5095770",
		"arXiv:2101.00001":                       "arxiv:2101.00001",
		"https://arxiv.org/abs/2101.00001v2":     "arxiv:2101.00001",
		"https://arxiv.org/pdf/2101.00001v2.pdf": "arxiv:2101.00001",
		"https://example.com/paper.pdf":          "https://example.com/paper.pdf",
		"/home/u/x.pdf":                          "",
		"just words":                             "",
	} {
		if got := Link(in); got != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
}
