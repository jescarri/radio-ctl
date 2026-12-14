FeatureScript 3149;
import(path : "onshape/std/common.fs", version : "3149.0");

// Radio interface PCB faceplates (verification print).
// Onshape: https://cad.onshape.com/documents/cfbad3d57a0595358a060b63/w/627ddb71dfe5b4c220027139/e/91d72aa70fd0b2d732d989f1
// Source: 3d-models/MEASUREMENTS.md.
// X = mm from board left edge viewed from outside; Y = mm above PCB top surface.
// Plates are 3 mm thick along +Z. PCB is 90.05 wide, 1.5 thick.
const PCB_W = 90.05;
const PCB_T = 1.5;
const PLATE_T = 3;

function plate(context is Context, id is Id, name is string, yOff, top, circles is array, rects is array)
{
    const sk = newSketchOnPlane(context, id + "sk", { "sketchPlane" : plane(vector(0, yOff, 0) * millimeter, vector(0, 0, 1)) });
    skRectangle(sk, "outer", { "firstCorner" : vector(0, -PCB_T - 3) * millimeter, "secondCorner" : vector(PCB_W, top) * millimeter });
    var i = 0;
    for (var c in circles)
    {
        skCircle(sk, "c" ~ i, { "center" : vector(c[0], c[1]) * millimeter, "radius" : c[2] / 2 * millimeter });
        i += 1;
    }
    for (var r in rects)
    {
        skRectangle(sk, "r" ~ i, { "firstCorner" : vector(r[0] - r[2] / 2, r[1] - r[3] / 2) * millimeter,
                    "secondCorner" : vector(r[0] + r[2] / 2, r[1] + r[3] / 2) * millimeter });
        i += 1;
    }
    skSolve(sk);
    opExtrude(context, id + "ext", {
        "entities" : qSketchRegion(id + "sk", true),
        "direction" : vector(0, 0, 1),
        "endBound" : BoundingType.BLIND,
        "endDepth" : PLATE_T * millimeter });
    setProperty(context, { "entities" : qCreatedBy(id + "ext", EntityType.BODY), "propertyType" : PropertyType.NAME, "value" : name });
}

annotation { "Feature Type Name" : "RadioFaceplates" }
export const radioFaceplates = defineFeature(function(context is Context, id is Id, definition is map)
    precondition {}
    {
        const lx = 58.05; // left RCA block centre X
        const rx = 79.95; // right RCA block centre X
        // RCA / audio face: plate from 4.5 below PCB top to 30 above
        plate(context, id + "rca", "Faceplate RCA side", 0, 30,
            [[18.3, 3.0, 10.5],                        // 3.5 mm jack (plug overmold 9.24)
             [lx, 5.4, 11], [lx, 20.7, 11],            // left RCA block barrels
             [rx, 5.4, 11], [rx, 20.7, 11],            // right RCA block barrels
             [lx - 7, 13.9, 2.8], [lx + 7, 13.9, 2.8], // RCA ear screw holes
             [rx - 7, 13.9, 2.8], [rx + 7, 13.9, 2.8]],
            [[41.2, 6.5, 12, 9.5]]);                   // mini-USB plug opening (plug 10.77 x 8.26)
        // mini-DIN face, placed 45 mm above the RCA plate
        plate(context, id + "din", "Faceplate mini-DIN side", 45, 16,
            [[16.89, 6.3, 13], [70.59, 6.3, 13]],   // mini-DIN plug 11.07
            []);
    }, {});
