FeatureScript 3149;
import(path : "onshape/std/common.fs", version : "3149.0");
// Radio interface project box: base, lid, and two slide-in faceplates.
// Onshape: https://cad.onshape.com/documents/cfbad3d57a0595358a060b63/w/830ca6d4af12fbbbede843d1/e/91d72aa70fd0b2d732d989f1
// Source: 3d-models/MEASUREMENTS.md. Units: mm. Box frame: X along the
// connector faces, Y from the mini-DIN end (Y=0) to the RCA end, Z up.
// The faceplates slide down into grooves in the base and are captured by the lid.
// Tolerances are for a Bambu Lab P1S (0.2 mm per side on sliding fits).

const PCB_W = 90.05;   // board length along the connector faces
const PCB_D = 70.10;   // board depth between the connector faces
const PCB_T = 1.5;
const SIDE = 15;       // extra room beside each non-connector edge (30 mm total)
const WALL = 4;        // side wall thickness
const GROOVE = 2;      // faceplate groove depth into the side walls
const FLOOR = 2.4;
const FLOOR_GROOVE = 1.2;
const LIP = 1.8;       // frame in front of each faceplate
const PT = 3;          // faceplate thickness
const CL = 0.2;        // sliding clearance per side
const RCA_GAP = 3.0;   // PCB RCA edge to RCA plate (RCA flange up to 2.7 + 0.3)
const H_BASE = 37;
const H_LID = 3;       // total height 40
const PCB_Z = 5;       // PCB bottom above box bottom
const R_CORNER = 4;    // vertical corner radius
const R_EDGE = 1.5;    // lid top / base bottom edge radius
const BOSS_D = 9;
const BOSS_TOP = 35;   // base boss top; lid boss fills 35..37
const LID_BOSS_D = 6.8; // lid boss clears the side wall
const INSERT_D = 4.0;  // M3 heat-set insert (OD 4.6-5, L 5.7)
const INSERT_L = 6.5;
const SCREW_D = 3.4;   // M3 clearance
const HEAD_D = 6.4;    // M3 socket head counterbore
const HEAD_L = 2.5;
const LED_D = 5.2;     // 5 mm LED press fit

const IW = PCB_W + 2 * SIDE;                // inner width 120.05
const BOX_W = IW + 2 * WALL;                // outer width 128.05
const S1 = LIP;                             // DIN slot start
const P1 = S1 + CL;                         // DIN plate outer face
const PCB_Y0 = P1 + PT;                     // PCB DIN edge (against DIN plate)
const P2 = PCB_Y0 + PCB_D + RCA_GAP;        // RCA plate inner face
const S2 = P2 - CL;                         // RCA slot start
const BOX_L = P2 + PT + CL + LIP;           // outer length 83.1
const PCB_X0 = WALL + SIDE;
const PCB_TOP = PCB_Z + PCB_T;              // board Z=0 in MEASUREMENTS.md
const PLATE_Z0 = FLOOR - FLOOR_GROOVE + CL;
const PLATE_Z1 = H_BASE + 1;                // 1 mm into the lid groove

function bxP(x, y, z) { return vector(x, y, z) * millimeter; }

function bxCube(context is Context, id is Id, a is array, b is array) returns Query
{
    fCuboid(context, id, { "corner1" : bxP(a[0], a[1], a[2]), "corner2" : bxP(b[0], b[1], b[2]) });
    return qCreatedBy(id, EntityType.BODY);
}

function bxZCyl(context is Context, id is Id, x, y, d, z0, z1) returns Query
{
    fCylinder(context, id, { "bottomCenter" : bxP(x, y, z0), "topCenter" : bxP(x, y, z1), "radius" : d / 2 * millimeter });
    return qCreatedBy(id, EntityType.BODY);
}

function bxYCyl(context is Context, id is Id, x, z, d, y0, y1) returns Query
{
    fCylinder(context, id, { "bottomCenter" : bxP(x, y0, z), "topCenter" : bxP(x, y1, z), "radius" : d / 2 * millimeter });
    return qCreatedBy(id, EntityType.BODY);
}

function bxCut(context is Context, id is Id, target is Query, tools is array)
{
    opBoolean(context, id, { "tools" : qUnion(tools), "targets" : target, "operationType" : BooleanOperationType.SUBTRACTION });
}

function bxJoin(context is Context, id is Id, target is Query, tools is array)
{
    opBoolean(context, id, { "tools" : qUnion(concatenateArrays([[target], tools])), "operationType" : BooleanOperationType.UNION });
}

// Rounded slab: vertical corners R_CORNER, edges of the face at faceZ R_EDGE.
function bxSlab(context is Context, id is Id, z0, z1, faceZ) returns Query
{
    const body = bxCube(context, id + "blk", [0, 0, z0], [BOX_W, BOX_L, z1]);
    opFillet(context, id + "fv", { "entities" : qParallelEdges(qOwnedByBody(body, EntityType.EDGE), vector(0, 0, 1)), "radius" : R_CORNER * millimeter });
    const face = qContainsPoint(qOwnedByBody(body, EntityType.FACE), bxP(BOX_W / 2, BOX_L / 2, faceZ));
    opFillet(context, id + "fe", { "entities" : qAdjacent(face, AdjacencyType.EDGE, EntityType.EDGE), "radius" : R_EDGE * millimeter });
    return body;
}

function bxBossXY() returns array
{
    const bx = WALL + BOSS_D / 2 - 1; // sunk 1 mm into the wall
    const y1 = S1 + PT + 2 * CL + BOSS_D / 2 + 0.3;
    const y2 = S2 - BOSS_D / 2 - 0.3;
    return [[bx, y1], [BOX_W - bx, y1], [bx, y2], [BOX_W - bx, y2]];
}

// Faceplate at y0..y0+PT. Holes: circles [x, z, d], rects [x, z, w, h] in box coordinates.
function bxPlate(context is Context, id is Id, name is string, y0, circles is array, rects is array)
{
    const body = bxCube(context, id + "blk", [WALL - GROOVE + CL, y0, PLATE_Z0], [BOX_W - WALL + GROOVE - CL, y0 + PT, PLATE_Z1]);
    var tools = [];
    var i = 0;
    for (var c in circles)
    {
        tools = append(tools, bxYCyl(context, id + ("c" ~ i), c[0], c[1], c[2], y0 - 1, y0 + PT + 1));
        i += 1;
    }
    for (var r in rects)
    {
        tools = append(tools, bxCube(context, id + ("r" ~ i), [r[0] - r[2] / 2, y0 - 1, r[1] - r[3] / 2], [r[0] + r[2] / 2, y0 + PT + 1, r[1] + r[3] / 2]));
        i += 1;
    }
    bxCut(context, id + "cut", body, tools);
    setProperty(context, { "entities" : body, "propertyType" : PropertyType.NAME, "value" : name });
}

annotation { "Feature Type Name" : "RadioProjectBox" }
export const radioProjectBox = defineFeature(function(context is Context, id is Id, definition is map)
    precondition {}
    {
        // ---------- base ----------
        const base = bxSlab(context, id + "base", 0, H_BASE, 0);
        var cuts = [bxCube(context, id + "cav", [WALL, -1, FLOOR], [BOX_W - WALL, BOX_L + 1, H_BASE + 1])];
        var s = 0;
        for (var sy in [S1, S2])
        {
            const y1 = sy + PT + 2 * CL;
            cuts = append(cuts, bxCube(context, id + ("gl" ~ s), [WALL - GROOVE, sy, FLOOR - FLOOR_GROOVE], [WALL + 0.01, y1, H_BASE + 1]));
            cuts = append(cuts, bxCube(context, id + ("gr" ~ s), [BOX_W - WALL - 0.01, sy, FLOOR - FLOOR_GROOVE], [BOX_W - WALL + GROOVE, y1, H_BASE + 1]));
            cuts = append(cuts, bxCube(context, id + ("gf" ~ s), [WALL - GROOVE, sy, FLOOR - FLOOR_GROOVE], [BOX_W - WALL + GROOVE, y1, FLOOR + 0.01]));
            s += 1;
        }
        bxCut(context, id + "baseCut", base, cuts);

        var adds = [];
        var holes = [];
        var k = 0;
        for (var b in bxBossXY())
        {
            adds = append(adds, bxZCyl(context, id + ("boss" ~ k), b[0], b[1], BOSS_D, FLOOR - 0.01, BOSS_TOP));
            k += 1;
        }
        // PCB corner pads and side fences
        const px1 = PCB_X0 + PCB_W;
        const py1 = PCB_Y0 + PCB_D;
        var n = 0;
        for (var pad in [[PCB_X0, PCB_Y0 + 0.2], [px1 - 6, PCB_Y0 + 0.2], [PCB_X0, py1 - 6], [px1 - 6, py1 - 6]])
        {
            adds = append(adds, bxCube(context, id + ("pad" ~ n), [pad[0], pad[1], FLOOR - 0.01], [pad[0] + 6, pad[1] + 5.8, PCB_Z]));
            n += 1;
        }
        for (var fy in [PCB_Y0 + 15, PCB_Y0 + PCB_D - 25])
        {
            adds = append(adds, bxCube(context, id + ("fl" ~ n), [PCB_X0 - 3.3, fy, FLOOR - 0.01], [PCB_X0 - 0.3, fy + 10, PCB_TOP + 1.5]));
            adds = append(adds, bxCube(context, id + ("fr" ~ n), [px1 + 0.3, fy, FLOOR - 0.01], [px1 + 3.3, fy + 10, PCB_TOP + 1.5]));
            n += 1;
        }
        bxJoin(context, id + "baseAdd", base, adds);
        k = 0;
        for (var b in bxBossXY())
        {
            holes = append(holes, bxZCyl(context, id + ("ins" ~ k), b[0], b[1], INSERT_D, BOSS_TOP - INSERT_L, BOSS_TOP + 1));
            holes = append(holes, bxZCyl(context, id + ("pil" ~ k), b[0], b[1], 2.8, BOSS_TOP - INSERT_L - 4, BOSS_TOP - INSERT_L + 0.01));
            k += 1;
        }
        bxCut(context, id + "baseHoles", base, holes);
        setProperty(context, { "entities" : base, "propertyType" : PropertyType.NAME, "value" : "Box base" });

        // ---------- lid ----------
        const lid = bxSlab(context, id + "lid", H_BASE, H_BASE + H_LID, H_BASE + H_LID);
        var lidAdds = [];
        k = 0;
        for (var b in bxBossXY())
        {
            lidAdds = append(lidAdds, bxZCyl(context, id + ("lboss" ~ k), b[0], b[1], LID_BOSS_D, BOSS_TOP, H_BASE + 0.01));
            k += 1;
        }
        bxJoin(context, id + "lidAdd", lid, lidAdds);
        var lidCuts = [];
        s = 0;
        for (var sy in [S1, S2])
        {
            lidCuts = append(lidCuts, bxCube(context, id + ("lg" ~ s), [WALL - GROOVE, sy, H_BASE - 0.01], [BOX_W - WALL + GROOVE, sy + PT + 2 * CL, PLATE_Z1 + 0.3]));
            s += 1;
        }
        k = 0;
        for (var b in bxBossXY())
        {
            lidCuts = append(lidCuts, bxZCyl(context, id + ("lh" ~ k), b[0], b[1], SCREW_D, BOSS_TOP - 1, H_BASE + H_LID + 1));
            lidCuts = append(lidCuts, bxZCyl(context, id + ("lc" ~ k), b[0], b[1], HEAD_D, H_BASE + H_LID - HEAD_L, H_BASE + H_LID + 1));
            k += 1;
        }
        bxCut(context, id + "lidCut", lid, lidCuts);
        setProperty(context, { "entities" : lid, "propertyType" : PropertyType.NAME, "value" : "Box lid" });

        // ---------- faceplates ----------
        // Mini-DIN face, seen from outside: board X maps to box X = PCB_X0 + X.
        const dz = PCB_TOP;
        const ledZ = PCB_TOP + 20;
        bxPlate(context, id + "din", "Faceplate mini-DIN side", P1,
            [[PCB_X0 + 16.89, dz + 6.3, 13], [PCB_X0 + 70.59, dz + 6.3, 13],   // mini-DIN (plug 11.07)
             [BOX_W / 2 - 12, ledZ, LED_D], [BOX_W / 2, ledZ, LED_D], [BOX_W / 2 + 12, ledZ, LED_D]], // 3x 5 mm LED
            []);
        // RCA face, seen from outside: board X maps to box X = PCB_X0 + PCB_W - X.
        const rx0 = PCB_X0 + PCB_W;
        const lx = 58.05;
        const rx = 79.95;
        bxPlate(context, id + "rca", "Faceplate RCA side", P2,
            [[rx0 - 18.3, dz + 3.0, 10.5],                                    // 3.5 mm jack
             [rx0 - lx, dz + 5.4, 11], [rx0 - lx, dz + 20.7, 11],             // left RCA block
             [rx0 - rx, dz + 5.4, 11], [rx0 - rx, dz + 20.7, 11],             // right RCA block
             [rx0 - lx + 7, dz + 13.9, 2.8], [rx0 - lx - 7, dz + 13.9, 2.8], // RCA ear screws
             [rx0 - rx + 7, dz + 13.9, 2.8], [rx0 - rx - 7, dz + 13.9, 2.8]],
            [[rx0 - 41.2, dz + 6.5, 12, 9.5]]);                               // mini-USB
    }, {});
