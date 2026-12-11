package guideimport

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// mockDraft is one organised draft card of the staging listing import. The
// fixture covers what a public listing usually says; the host-only details
// (Wi-Fi password, door code) are deliberately absent, so the must-have
// checklist on the Guide tab has something to ask for.
type mockDraft struct {
	Kind, Location, Steps, WatchOut string
}

var mockDrafts = []mockDraft{
	{
		Kind:     "checkin",
		Location: "Vchod z ulice. Před vchodem je na zdi bezpečnostní schránka.",
		Steps:    "Check-in je od 15:00, check-out do 10:00.\nPřed příjezdem vám pošleme zprávu s přesným časem a instrukcemi.\nPo příjezdu zkontrolujte, že počet lůžek odpovídá rezervaci.",
		WatchOut: "Pozdější příjezd po 21:00 nahlaste předem, ať vás můžeme přijmout.",
	},
	{
		Kind:     "parking",
		Location: "Ulice před domem, modrá zóna.",
		Steps:    "Parkování na ulici je placené od pondělí do pátku v pracovní době.\nPřed domem je jedno místo pro krátkodobé vyložení zavazadel.",
		WatchOut: "Parkovací automat přijímá kartu i mince. Platba se hradí do aplikace provozovatele zóny.",
	},
	{
		Kind:     "getting_here",
		Location: "Nejbližší MHD je tramvaj na zastávce přes ulici.",
		Steps:    "Z letiště nebo hlavního nádraží jeďte MHD nebo taxi, cesta trvá zhruba 30 minut.\nOd tramvajové zastávky je to pěšky asi 3 minuty.",
		WatchOut: "",
	},
	{
		Kind:     "heating",
		Location: "Termostat je v obývacím pokoji u dveří na balkon.",
		Steps:    "Topení se ovládá termostatem. Doporučená teplota je 21 °C.\nPřed odchodem prosím teplotu snižte, ať topení zbytečně neběží.",
		WatchOut: "Okna v zimě větrejte krátce a intenzivně, ne dlouho pootevřená.",
	},
	{
		Kind:     "kitchen_appliances",
		Location: "Kuchyňská linka, vestavěné spotřebiče pod deskou.",
		Steps:    "Indukční varná deska, trouba, lednice s mrazákem a myčka.\nKávovar je na lince vedle dřezu, návod je přilepený na dvířkách skříňky.",
		WatchOut: "Myčku spouštějte až naplno, ať šetříte vodu i elektřinu.",
	},
	{
		Kind:     "house_rules",
		Location: "",
		Steps:    "Klidový režim od 22:00 do 7:00.\nKouření je v celém bytě zakázáno, na balkonu i na chodbě.\nDomácí zvířata nejsou povolena.",
		WatchOut: "Maximální počet osob je uveden v rezervaci. Vyšší počet není povolen.",
	},
	{
		Kind:     "trash",
		Location: "Popelnice jsou ve dvoře vedle vchodu, tříděný odpad v zeleném boxu.",
		Steps:    "Směsný odpad do černé popelnice, plasty do žluté, papír do modré.\nPřed odjezdem prosím vynesete odpadky do venkovního kontejneru.",
		WatchOut: "",
	},
	{
		Kind:     "checkout",
		Location: "",
		Steps:    "Check-out je do 10:00.\nPřed odchodem prosím vypněte světla a klimatizaci a zamkněte okna.\nKlíče nechte na místě, které jste dostali při příjezdu.",
		WatchOut: "Pozdější odjezd jen po domluvě, podle obsazenosti.",
	},
	{
		Kind:     "area_tips",
		Location: "Čtvrť kolem bytu.",
		Steps:    "V okolí je pekárna, dobrá kavárna a večerka otevřená do 22:00.\nNejbližší lékárna je na hlavní třídě, asi 5 minut pěšky.",
		WatchOut: "",
	},
}

// SeedMockDrafts writes the staging draft fixture for one apartment, using the
// same write rules as a real merge: host text, done cards and skipped cards
// stay as they are. It makes no outbound call. It returns how many cards it
// created or refreshed.
func SeedMockDrafts(ctx context.Context, pool *pgxpool.Pool, apartmentID int64, source string, at time.Time) (int, error) {
	j := &Job{Pool: pool, Now: func() time.Time { return at }}
	written := 0
	for _, d := range mockDrafts {
		ok, err := j.write(ctx, apartmentID, source, map[string]any{
			"kind":      d.Kind,
			"location":  d.Location,
			"steps":     d.Steps,
			"watch_out": d.WatchOut,
		})
		if err != nil {
			return written, err
		}
		if ok {
			written++
		}
	}
	return written, nil
}
